package main

import (
	"bytes"
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"mjtop/internal/monitor"
)

// TestMain runs mjtop itself when TestTerminal starts this binary again.
func TestMain(m *testing.M) {
	if os.Getenv("MJTOP_TEST_TERMINAL") != "" {
		main()
		return
	}
	os.Exit(m.Run())
}

func TestTerminal(t *testing.T) {
	s := monitor.New()
	defer s.Close()
	snap := s.Sample(monitor.Options{})
	want := "MJTOP PID GPU% Command " + snap.GPUError
	if len(snap.GPUs) > 0 {
		want += snap.Driver + " " + snap.GPUs[0].Name
	}

	// script runs a command in a new terminal and exits with its status.
	cmd := exec.Command("/usr/bin/script", "-q", "/dev/null", "/bin/sh", "-c", `stty rows 44 columns 120; exec "$0"`, os.Args[0])
	cmd.Env = append(os.Environ(), "MJTOP_TEST_TERMINAL=1", "TERM=xterm-256color")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	timeout := time.AfterFunc(20*time.Second, func() { cmd.Process.Kill() })
	defer timeout.Stop()

	// Words arrive separately because the screen moves the cursor over blanks.
	var screen []byte
	buf := make([]byte, 1<<16)
	for word := range strings.FieldsSeq(want) {
		for !bytes.Contains(screen, []byte(word)) {
			n, err := stdout.Read(buf)
			if err != nil {
				t.Fatalf("no %q on the screen: %v\n%.2000q", word, err, screen)
			}
			screen = append(screen, buf[:n]...)
		}
	}
	io.WriteString(stdin, "q")
	io.Copy(io.Discard, stdout)
	if err := cmd.Wait(); err != nil {
		t.Errorf("after pressing q: %v", err)
	}
}
