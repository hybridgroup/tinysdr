//go:build !esp32s3 || !scheduler.cores

package main

import "github.com/hybridgroup/tinysdr/protocol"

func startWorker() (serve func(*protocol.Server)) { return func(*protocol.Server) {} }
