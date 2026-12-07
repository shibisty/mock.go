package toxics_test

import (
	"bufio"
	"errors"
	"io"
	"net"
	"syscall"
	"testing"
	"time"

	"mock/toxiproxy/toxics"
)

const msg = "reset toxic payload\n"

func TestResetToxicNoTimeout(t *testing.T) {
	resetTCPHelper(t, ToxicToJson(t, "resettcp", "reset_peer", "upstream", &toxics.ResetToxic{}))
}

func TestResetToxicWithTimeout(t *testing.T) {
	start := time.Now()
	resetToxic := toxics.ResetToxic{Timeout: 100}
	resetTCPHelper(t, ToxicToJson(t, "resettcp", "reset_peer", "upstream", &resetToxic))
	AssertDeltaTime(t,
		"Reset after timeout",
		time.Since(start),
		time.Duration(resetToxic.Timeout)*time.Millisecond,
		time.Duration(resetToxic.Timeout+10)*time.Millisecond,
	)
}

func TestResetToxicWithTimeoutDownstream(t *testing.T) {
	start := time.Now()
	resetToxic := toxics.ResetToxic{Timeout: 100}
	resetTCPHelper(t, ToxicToJson(t, "resettcp", "reset_peer", "downstream", &resetToxic))
	AssertDeltaTime(t,
		"Reset after timeout",
		time.Since(start),
		time.Duration(resetToxic.Timeout)*time.Millisecond,
		time.Duration(resetToxic.Timeout+10)*time.Millisecond,
	)
}

func checkConnectionState(t *testing.T, listenAddress string) {
	conn, err := net.Dial("tcp", listenAddress)
	if err != nil {
		t.Error("Unable to dial TCP server", err)
	}
	if _, err := conn.Write([]byte(msg)); err != nil {
		t.Error("Failed writing TCP payload", err)
	}
	tmp := make([]byte, 1000)
	_, err = conn.Read(tmp)
	defer conn.Close()
	if !isConnReset(err) {
		t.Error(
			"Expected: connection reset by peer. Got:",
			err, "conn:", conn.RemoteAddr(), conn.LocalAddr(),
		)
	}
	// After a reset Unix reports EOF; Windows keeps reporting the reset.
	_, err = conn.Read(tmp)
	if err != io.EOF && !isConnReset(err) {
		t.Error("expected EOF from closed connection, got", err)
	}
}

// wsaeconnreset is WSAECONNRESET: Windows reports a reset with it, not with
// syscall.ECONNRESET (which there is an invented errno).
const wsaeconnreset = syscall.Errno(10054)

func isConnReset(err error) bool {
	var errno syscall.Errno
	return errors.As(err, &errno) && (errno == syscall.ECONNRESET || errno == wsaeconnreset)
}

func resetTCPHelper(t *testing.T, toxicJSON io.Reader) {
	ln, err := net.Listen("tcp", "localhost:0")
	if err != nil {
		t.Fatal("Failed to create TCP server", err)
	}
	defer ln.Close()
	proxy := NewTestProxy("test", ln.Addr().String())
	proxy.Start()
	proxy.Toxics.AddToxicJson(toxicJSON)
	defer proxy.Stop()

	go func() {
		conn, err := ln.Accept()
		if err != nil {
			t.Error("Unable to accept TCP connection", err)
		}
		defer ln.Close()
		scan := bufio.NewScanner(conn)
		if scan.Scan() {
			conn.Write([]byte(msg))
		}
	}()
	checkConnectionState(t, proxy.Listen)
}
