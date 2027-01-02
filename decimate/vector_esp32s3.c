//go:build esp32s3

#include <stdint.h>

// Both cores share the cache for code in flash.
#define RAM_CODE __attribute__((section(".iram1")))

// See Processor Instruction Extensions in the ESP32-S3 technical reference manual.

void decimate_enable(void) {
	// Coprocessor 3 has the vector registers.
	uint32_t v;
	__asm__ volatile("rsr.cpenable %0\n or %0, %0, %1\n wsr.cpenable %0\n rsync" : "=&a"(v) : "a"(1 << 3));
}

static const int16_t rotation[4][8] __attribute__((aligned(16))) = {
	{64, 0, -64, 0, 64, 0, -64, 0},
	{0, -4096, 0, 4096, 0, -4096, 0, 4096},
	{0, 64, 0, -64, 0, 64, 0, -64},
	{4096, 0, -4096, 0, 4096, 0, -4096, 0},
};

// A shift by 6 puts I in the top of the low half. Q is in the bottom of the high half,
// and a product with 4096 that is shifted back by 6 puts it in the top.
RAM_CODE void decimate_unpack(const uint32_t *in, int16_t *i, int16_t *q, int32_t blocks) {
	static const int16_t scale = 4096;
	const int16_t *s = &scale;
	__asm__ volatile(
		"ssr %[six]\n"
		"ee.vldbc.16 q7, %[s]\n"
		"loopgtz %[n], 1f\n"
		"ee.vld.128.ip q0, %[in], 16\n"
		"ee.vld.128.ip q1, %[in], 16\n"
		"ee.vsl.32 q0, q0\n"
		"ee.vsl.32 q1, q1\n"
		"ee.vunzip.16 q0, q1\n"
		"ee.vmul.s16 q1, q1, q7\n"
		"ee.vst.128.ip q0, %[i], 16\n"
		"ee.vst.128.ip q1, %[q], 16\n"
		"1:\n"
		: [in] "+a"(in), [i] "+a"(i), [q] "+a"(q)
		: [n] "a"(blocks), [s] "a"(s), [six] "a"(6)
		: "memory");
}

// This also multiplies sample n by j to the power n.
RAM_CODE void decimate_unpack_rotate(const uint32_t *in, int16_t *i, int16_t *q, int32_t blocks) {
	const int16_t *r = rotation[0];
	__asm__ volatile(
		"ssr %[six]\n"
		"ee.vld.128.ip q4, %[r], 16\n"
		"ee.vld.128.ip q5, %[r], 16\n"
		"ee.vld.128.ip q6, %[r], 16\n"
		"ee.vld.128.ip q7, %[r], 16\n"
		"loopgtz %[n], 1f\n"
		"ee.vld.128.ip q0, %[in], 16\n"
		"ee.vld.128.ip q1, %[in], 16\n"
		"ee.vsl.32 q0, q0\n"
		"ee.vsl.32 q1, q1\n"
		"ee.vunzip.16 q0, q1\n"
		"ee.vmul.s16 q2, q0, q4\n"
		"ee.vmul.s16 q3, q1, q5\n"
		"ee.vadds.s16 q2, q2, q3\n"
		"ee.vmul.s16 q3, q0, q6\n"
		"ee.vst.128.ip q2, %[i], 16\n"
		"ee.vmul.s16 q2, q1, q7\n"
		"ee.vadds.s16 q3, q3, q2\n"
		"ee.vst.128.ip q3, %[q], 16\n"
		"1:\n"
		: [in] "+a"(in), [i] "+a"(i), [q] "+a"(q), [r] "+a"(r)
		: [n] "a"(blocks), [six] "a"(6)
		: "memory");
}

// Four vectors of taps stay in registers.
RAM_CODE static void fir4(const int16_t *x, const int16_t *taps, int16_t *out, int32_t count, int32_t shift) {
	int32_t sum, half = 1 << (shift - 1), zero = 0;
	__asm__ volatile(
		"ssr %[shift]\n"
		"ee.vld.128.ip q4, %[t], 16\n"
		"ee.vld.128.ip q5, %[t], 16\n"
		"ee.vld.128.ip q6, %[t], 16\n"
		"ee.vld.128.ip q7, %[t], 16\n"
		"ee.vld.128.ip q0, %[x], 16\n"
		"ee.vld.128.ip q1, %[x], 16\n"
		"ee.vld.128.ip q2, %[x], 16\n"
		"loopgtz %[n], 1f\n"
		"ee.zero.accx\n"
		"ee.vld.128.ip q3, %[x], 16\n"
		"ee.vmulas.s16.accx q0, q4\n"
		"ee.orq q0, q1, q1\n"
		"ee.vmulas.s16.accx q1, q5\n"
		"ee.orq q1, q2, q2\n"
		"ee.vmulas.s16.accx q2, q6\n"
		"ee.orq q2, q3, q3\n"
		"ee.vmulas.s16.accx q3, q7\n"
		"ee.srs.accx %[sum], %[zero], 0\n"
		"add %[sum], %[sum], %[half]\n"
		"sra %[sum], %[sum]\n"
		"clamps %[sum], %[sum], 15\n"
		"s16i %[sum], %[out], 0\n"
		"addi %[out], %[out], 2\n"
		"1:\n"
		: [x] "+a"(x), [t] "+a"(taps), [out] "+a"(out), [sum] "=&a"(sum)
		: [n] "a"(count), [shift] "a"(shift), [half] "a"(half), [zero] "a"(zero)
		: "memory");
}

// The loads are early enough that no multiplication waits for them.
RAM_CODE static int32_t dot2(const int16_t *x, const int16_t *t, int32_t pairs, int32_t shift, int32_t half) {
	int32_t sum, zero = 0;
	__asm__ volatile(
		"ssr %[shift]\n"
		"ee.zero.accx\n"
		"ee.vld.128.ip q0, %[x], 16\n"
		"ee.vld.128.ip q1, %[t], 16\n"
		"ee.vld.128.ip q2, %[x], 16\n"
		"loopgtz %[n], 1f\n"
		"ee.vmulas.s16.accx.ld.ip q3, %[t], 16, q0, q1\n"
		"ee.vld.128.ip q0, %[x], 16\n"
		"ee.vmulas.s16.accx.ld.ip q1, %[t], 16, q2, q3\n"
		"ee.vld.128.ip q2, %[x], 16\n"
		"1:\n"
		"ee.srs.accx %[sum], %[zero], 0\n"
		"add %[sum], %[sum], %[half]\n"
		"sra %[sum], %[sum]\n"
		"clamps %[sum], %[sum], 15\n"
		: [x] "+a"(x), [t] "+a"(t), [sum] "=&a"(sum)
		: [n] "a"(pairs), [shift] "a"(shift), [half] "a"(half), [zero] "a"(zero)
		: "memory");
	return sum;
}

RAM_CODE static int32_t dot(const int16_t *x, const int16_t *t, int32_t vectors, int32_t shift, int32_t half) {
	int32_t sum, zero = 0;
	__asm__ volatile(
		"ssr %[shift]\n"
		"ee.zero.accx\n"
		"ee.vld.128.ip q0, %[x], 16\n"
		"loopgtz %[n], 1f\n"
		"ee.vld.128.ip q1, %[t], 16\n"
		"ee.vmulas.s16.accx.ld.ip q0, %[x], 16, q0, q1\n"
		"1:\n"
		"ee.srs.accx %[sum], %[zero], 0\n"
		"add %[sum], %[sum], %[half]\n"
		"sra %[sum], %[sum]\n"
		"clamps %[sum], %[sum], 15\n"
		: [x] "+a"(x), [t] "+a"(t), [sum] "=&a"(sum)
		: [n] "a"(vectors), [shift] "a"(shift), [half] "a"(half), [zero] "a"(zero)
		: "memory");
	return sum;
}

RAM_CODE void decimate_fir(const int16_t *x, const int16_t *taps, int16_t *out, int32_t vectors, int32_t count, int32_t hop, int32_t stride, int32_t shift) {
	int32_t half = 1 << (shift - 1);
	if (vectors == 4 && hop == 8 && stride == 1) {
		fir4(x, taps, out, count, shift);
		return;
	}
	for (; count > 0; count--, x += hop, out += stride) {
		*out = vectors & 1 ? dot(x, taps, vectors, shift, half) : dot2(x, taps, vectors / 2, shift, half);
	}
}

RAM_CODE void decimate_move(int16_t *to, const int16_t *from, int32_t vectors) {
	__asm__ volatile(
		"loopgtz %[n], 1f\n"
		"ee.vld.128.ip q0, %[from], 16\n"
		"ee.vst.128.ip q0, %[to], 16\n"
		"1:\n"
		: [to] "+a"(to), [from] "+a"(from)
		: [n] "a"(vectors)
		: "memory");
}
