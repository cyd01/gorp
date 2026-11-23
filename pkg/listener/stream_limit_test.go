package listener

import (
	"io"
	"net"
	"testing"
)

func TestCopyDuplexEnforcesAggregateStreamLimit(t *testing.T) {
	client, proxyClient := net.Pipe()
	proxyUpstream, upstream := net.Pipe()
	defer client.Close()
	defer upstream.Close()

	go copyDuplex(proxyClient, proxyUpstream, 5, proxyClient)

	upstreamDone := make(chan error, 1)
	go func() {
		request := make([]byte, 3)
		if _, err := io.ReadFull(upstream, request); err != nil {
			upstreamDone <- err
			return
		}
		if string(request) != "req" {
			upstreamDone <- io.ErrUnexpectedEOF
			return
		}
		upstreamDone <- nil
		_, _ = upstream.Write([]byte("resp"))
	}()

	if _, err := client.Write([]byte("req")); err != nil {
		t.Fatalf("write request stream: %v", err)
	}
	response, err := io.ReadAll(client)
	if err != nil {
		t.Fatalf("read limited response stream: %v", err)
	}
	if string(response) != "re" {
		t.Fatalf("response stream = %q, want %q after aggregate 5-byte limit", response, "re")
	}
	if err := <-upstreamDone; err != nil {
		t.Fatalf("upstream exchange: %v", err)
	}
}
