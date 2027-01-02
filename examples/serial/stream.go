//go:build esp32s3 && scheduler.cores

package main

import (
	"machine"

	"github.com/hybridgroup/tinysdr"
	"github.com/hybridgroup/tinysdr/protocol"
)

var streamMemory protocol.StreamMemory

// startWorker uses the second core for streams of the server that it gets later.
// Call it before Enable, which leaves no room for another stack in one piece.
func startWorker() (serve func(*protocol.Server)) {
	machine.AssignCore(0)
	servers := make(chan *protocol.Server)
	go func() {
		machine.AssignCore(1)
		server := <-servers
		server.Work(&streamMemory)
	}()
	return func(s *protocol.Server) { servers <- s }
}

func (radio) StreamRate() tinysdr.Rate { return tinysdr.StreamRate }

func (radio) Stream(process func(first uint64, samples []tinysdr.Sample) bool) error {
	return tinysdr.Stream(process)
}
