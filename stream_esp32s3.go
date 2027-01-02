//go:build esp32s3

package tinysdr

import (
	"runtime/interrupt"
	"runtime/volatile"
	"time"
	"unsafe"
)

// StreamRate is the sample rate of Stream.
const StreamRate = Rate16M

// These come from adctrig in Espressif librftest.a for the ESP32-S3, see
// https://github.com/espressif/esp-phy-lib/tree/master/esp32s3
const (
	// The capture starts again at the first word, until the trigger stops it.
	controlCircular = 1 << 17
	// This register holds the position of the next sample.
	positionAddr = 0x60033D60
	positionMask = bankWords - 1
)

const (
	// Larger pieces are faster. Near the end of a bank, there is only time for a small one.
	largePiece = 1024
	smallPiece = 512
	// pieceMargin is for the work after a piece.
	pieceMargin = 192
	streamEarly = smallPiece + pieceMargin
	// streamPeriod is the time between swaps in samples. A bank records for longer
	// if the swap is late, but must not reach its first sample again.
	streamPeriod = bankWords - 2*streamEdge
	// streamEdge words after the expected end of a bank show where it really ends.
	streamEdge = 128
	// streamTries is how many banks in a row may be lost.
	streamTries = 100
)

// part is a range of samples in a bank. The position of a sample in its bank is
// the low part of its number in the stream.
type part struct {
	bank       uintptr
	first, end uint64
}

// ring is the state of a stream.
type ring struct {
	now   part
	base  uint64 // not after the first sample of now, and less than a turn ago
	mark  uint64 // when to swap the bank of now, and the first marked word
	ready [banks - 1]part
	count int // of ready
	lost  int // banks in a row
	start time.Time
	owner uint32 // without a bank
}

// Stream records without gaps and calls process with the samples and the number of
// the first one, until it returns false. Lost samples leave a gap in the numbers.
// Run it on a core of its own. Capture must not run at the same time.
func Stream(process func(first uint64, samples []Sample) bool) error {
	divider, _ := controlDivider(StreamRate)
	owner, ctrl, lane := reg(ownerAddr), reg(controlAddr), reg(laneAddr)
	oldOwner, oldLane := owner.Get(), lane.Get()

	r := ring{mark: streamPeriod, owner: oldOwner &^ ownerMask}
	for bank := range uintptr(banks) {
		r.free(bank)
	}
	r.lend(0)
	lane.Set(laneIQ)
	// Without a trigger, this starts at once.
	ctrl.Set(controlEnable | controlCircular | bankWords | divider)
	r.start = time.Now()
	err := r.run(process)
	ctrl.Set(0)
	lane.Set(oldLane)
	owner.Set(oldOwner)
	return err
}

// run has no defer, because TinyGo then saves all registers before every call.
// It is in RAM, because both cores share the cache for code in flash.
//
//go:section .iram1
func (r *ring) run(process func(first uint64, samples []Sample) bool) error {
	for {
		at := r.recorded()
		if at+streamEarly >= r.mark {
			if !r.swap() {
				return ErrTimeout
			}
			continue
		}
		if r.count == 0 {
			continue
		}
		p := &r.ready[0]
		first := p.first
		size := uint64(largePiece)
		if at+largePiece+pieceMargin >= r.mark {
			size = smallPiece
		}
		p.first = min(p.end, (first+size)&^(size-1))
		if !process(first, samples(p.bank, first, p.first)) {
			return nil
		}
		if p.first == p.end {
			r.drop()
		}
	}
}

// drop removes the oldest part and frees its bank.
func (r *ring) drop() {
	bank := r.ready[0].bank
	r.ready[0] = r.ready[1]
	r.count--
	r.free(bank)
}

// free marks the words where a bank will end the next time.
func (r *ring) free(bank uintptr) {
	turns := uint64((bank + banks - r.now.bank) % banks)
	for k := range uint64(streamEdge) {
		word(bank, r.mark+turns*streamPeriod+k).Set(marker)
	}
}

func (r *ring) lend(bank uintptr) { reg(ownerAddr).Set(r.owner | ownerCapture<<bank) }

// swap waits until the current bank is full and lends the next one.
//
//go:section .iram1
func (r *ring) swap() bool {
	if r.count == len(r.ready) {
		// The next bank is still in use, so its samples are lost.
		r.drop()
	}
	old, mark := r.now, r.mark
	next := part{bank: (old.bank + 1) % banks}

	mask := interrupt.Disable()
	at := r.recorded()
	for i := 0; at < mark; i++ {
		if i == bankWords {
			interrupt.Restore(mask)
			return false
		}
		at = r.recorded()
	}
	r.lend(next.bank)
	// The last samples arrive in the old bank after this.
	for i := 0; r.recorded() < at+4 && r.recorded() >= at; i++ {
		if i == bankWords {
			interrupt.Restore(mask)
			return false
		}
	}
	interrupt.Restore(mask)

	r.mark = mark + streamPeriod
	// The position does not show if the capture went around more than once.
	clock := uint64(time.Since(r.start).Nanoseconds()) * 16 / 1000
	if clock > at+bankWords/2 {
		around := (clock - at + bankWords/2) &^ (bankWords - 1)
		at += around
		r.mark += around
	} else {
		for k := range uint64(streamEdge) {
			if word(old.bank, mark+k).Get() == marker {
				old.end = mark + k
				next.first = old.end
				r.ready[r.count] = old
				r.count++
				r.now, r.base, r.lost = next, next.first, 0
				return true
			}
		}
	}
	next.first = at + streamEdge
	r.now, r.base = next, at
	if r.mark < at+2*streamEarly || r.mark > at+bankWords-streamEdge {
		r.mark = at + streamPeriod
	}
	r.free(old.bank)
	r.lost++
	return r.lost < streamTries
}

// recorded returns the number of the next sample. It is right for one turn after base.
func (r *ring) recorded() uint64 {
	return r.base + uint64((reg(positionAddr).Get()-uint32(r.base))&positionMask)
}

func word(bank uintptr, number uint64) *volatile.Register32 {
	return reg(bankAddr + bank*bankSize + uintptr(number&positionMask)*4)
}

func samples(bank uintptr, first, end uint64) []Sample {
	p := bankAddr + bank*bankSize + uintptr(first&positionMask)*4
	return unsafe.Slice((*Sample)(unsafe.Pointer(p)), int(end-first))
}
