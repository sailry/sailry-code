package tasksnode

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestAcceptanceProcess(t *testing.T) {
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	t.Setenv("ACCEPTANCE_SECRET", "private-value")
	args := []string{binary, "-test.run=^TestAcceptanceHelper$", "--"}
	t.Run("literal arguments and scoped environment", func(t *testing.T) {
		if err := runAcceptanceProcess(t.Context(), dir, append(args, "probe", "$ACCEPTANCE_SECRET; abc *")); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(filepath.Join(dir, "probe")); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("no command or output in errors", func(t *testing.T) {
		err := runAcceptanceProcess(t.Context(), dir, append(args, "fail", "sensitive-param"))
		if err == nil || err.Error() != "acceptance command exited with code 19" {
			t.Fatalf("unexpected error: %v", err)
		}
		err = runAcceptanceProcess(t.Context(), dir, []string{filepath.Join(dir, "sensitive-binary"), "sensitive-param"})
		if err == nil || err.Error() != "could not start acceptance command" {
			t.Fatalf("unexpected startup error: %v", err)
		}
	})
	t.Run("deadline", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
		defer cancel()
		if err := runAcceptanceProcess(ctx, dir, append(args, "sleep")); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("expected deadline, got %v", err)
		}
	})
	t.Run("cancel command and descendants", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		result := make(chan error, 1)
		go func() {
			result <- runAcceptanceProcess(ctx, dir, append(args, "parent"))
		}()
		for {
			if _, err := os.Stat(filepath.Join(dir, "ready")); err == nil {
				break
			}
			select {
			case err := <-result:
				t.Fatalf("helper exited before starting descendant: %v", err)
			case <-time.After(10 * time.Millisecond):
			}
		}
		cancel()
		select {
		case err := <-result:
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("expected cancellation, got %v", err)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("canceled command did not exit")
		}
		// A surviving descendant writes this marker after 500ms.
		time.Sleep(time.Second)
		if _, err := os.Stat(filepath.Join(dir, "survived")); !os.IsNotExist(err) {
			t.Fatalf("descendant survived cancellation: %v", err)
		}
	})
}

func TestAcceptanceHelper(t *testing.T) {
	if len(os.Args) < 4 || os.Args[2] != "--" {
		return
	}
	switch os.Args[3] {
	case "checkpoint":
		if err := os.WriteFile(filepath.Join(os.Args[4], "started"), nil, 0600); err != nil {
			t.Fatal(err)
		}
		time.Sleep(5 * time.Second)
		fallthrough
	case "mark":
		if err := os.WriteFile(filepath.Join(os.Args[4], "finished"), nil, 0600); err != nil {
			t.Fatal(err)
		}
	case "probe":
		if len(os.Args) != 5 || os.Args[4] != "$ACCEPTANCE_SECRET; abc *" || os.Getenv("ACCEPTANCE_SECRET") != "" || os.Getenv("PATH") == "" {
			os.Exit(17)
		}
		if err := os.WriteFile("probe", nil, 0600); err != nil {
			t.Fatal(err)
		}
	case "fail":
		fmt.Fprintln(os.Stderr, "private diagnostic")
		os.Exit(19)
	case "parent":
		if err := exec.Command(os.Args[0], os.Args[1], "--", "child").Run(); err != nil {
			t.Fatal(err)
		}
	case "child":
		if err := os.WriteFile("ready", nil, 0600); err != nil {
			t.Fatal(err)
		}
		time.Sleep(500 * time.Millisecond)
		if err := os.WriteFile("survived", nil, 0600); err != nil {
			t.Fatal(err)
		}
	case "sleep":
		time.Sleep(5 * time.Second)
	}
}
