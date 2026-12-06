package main

import (
	"os/exec"
	"testing"
	"time"
)

func TestAliveIsFalseOnceTheProcessExits(t *testing.T) {
	cmd := exec.Command("sh", "-c", "exit 3")
	cmd.Stdout, cmd.Stderr = nil, nil
	p := &process{cmd: cmd, exited: make(chan struct{}), client: nil}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go func() {
		p.err = cmd.Wait()
		close(p.exited)
	}()
	if !p.alive() {
		t.Fatal("alive must be true right after Start")
	}
	deadline := time.Now().Add(5 * time.Second)
	for p.alive() {
		if time.Now().After(deadline) {
			t.Fatal("alive stayed true after the process exited: a zombie answers signal 0, so this is the bug")
		}
		time.Sleep(20 * time.Millisecond)
	}
}
