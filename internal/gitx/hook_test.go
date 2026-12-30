package gitx

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"specpin.dev/specpin/internal/testrepo"
)

func TestHookInstall(t *testing.T) {
	r := testrepo.New(t)
	r.Write("main.go", "package main\n")
	r.Commit("first")

	if err := InstallHook(r.Dir, false, false); err != nil {
		t.Fatal(err)
	}
	path, err := prePushPath(r.Dir)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), hookMarker) || !strings.Contains(string(data), "specpin verify --quiet") {
		t.Fatalf("got %q", data)
	}
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && fi.Mode()&0o111 == 0 {
		t.Fatal("hook should be executable")
	}
}

func TestHookRespectsHooksPath(t *testing.T) {
	r := testrepo.New(t)
	r.Write("main.go", "package main\n")
	r.Commit("first")

	custom := filepath.Join(r.Dir, "custom-hooks")
	if err := os.MkdirAll(custom, 0o755); err != nil {
		t.Fatal(err)
	}
	r.SetConfig("core.hooksPath", custom)

	if err := InstallHook(r.Dir, false, false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(custom, "pre-push")); err != nil {
		t.Fatalf("hook should be written under core.hooksPath: %v", err)
	}
	if _, err := os.Stat(filepath.Join(r.Dir, ".git", "hooks", "pre-push")); err == nil {
		t.Fatal("hook should not also be written under .git/hooks")
	}
}

func TestHookRefusesForeign(t *testing.T) {
	r := testrepo.New(t)
	r.Write("main.go", "package main\n")
	r.Commit("first")

	path, err := prePushPath(r.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("#!/bin/sh\nsome-other-tool\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := InstallHook(r.Dir, false, false); !errors.Is(err, ErrForeignHook) {
		t.Fatalf("got %v, want ErrForeignHook", err)
	}
	if err := InstallHook(r.Dir, false, true); err != nil {
		t.Fatalf("--force should overwrite a foreign hook: %v", err)
	}
	data, _ := os.ReadFile(path)
	if !strings.Contains(string(data), hookMarker) {
		t.Fatalf("got %q", data)
	}
}

func TestHookUninstallOnlyOurs(t *testing.T) {
	r := testrepo.New(t)
	r.Write("main.go", "package main\n")
	r.Commit("first")

	// Uninstalling when nothing was ever installed is not an error.
	if err := UninstallHook(r.Dir); err != nil {
		t.Fatal(err)
	}

	path, err := prePushPath(r.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("#!/bin/sh\nsome-other-tool\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := UninstallHook(r.Dir); !errors.Is(err, ErrForeignHook) {
		t.Fatalf("got %v, want ErrForeignHook for a hook we did not write", err)
	}

	if err := InstallHook(r.Dir, false, true); err != nil {
		t.Fatal(err)
	}
	if err := UninstallHook(r.Dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("our own hook should be gone after uninstall")
	}
}

func TestHookBlockMode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("executes the hook via sh directly; exercised on Linux/macOS CI")
	}
	r := testrepo.New(t)
	r.Write("main.go", "package main\n")
	r.Commit("first")

	// A stub `specpin` on PATH that always exits 3, standing in for a
	// real verify run reporting drift.
	stubDir := t.TempDir()
	stub := filepath.Join(stubDir, "specpin")
	if err := os.WriteFile(stub, []byte("#!/bin/sh\nexit 3\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	path := stubDir + ":" + os.Getenv("PATH")

	if err := InstallHook(r.Dir, true, false); err != nil {
		t.Fatal(err)
	}
	hookPath, err := prePushPath(r.Dir)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("sh", hookPath)
	cmd.Env = append(os.Environ(), "PATH="+path)
	if err := cmd.Run(); err == nil {
		t.Fatal("block mode should fail the push when verify exits 3")
	}

	// Warn-only (no --block) must not fail the push for the same stub.
	if err := InstallHook(r.Dir, false, true); err != nil {
		t.Fatal(err)
	}
	cmd = exec.Command("sh", hookPath)
	cmd.Env = append(os.Environ(), "PATH="+path)
	if err := cmd.Run(); err != nil {
		t.Fatalf("warn-only mode should never fail the push: %v", err)
	}
}

// runHook runs the hook with a PATH that holds only a fake specpin (or none).
func runHook(t *testing.T, block, haveSpecpin bool, verifyExit int, env ...string) (int, string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("hooks run through Git's sh; the CI tests them on Linux and macOS")
	}
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no sh")
	}
	dir := t.TempDir()
	hook := filepath.Join(dir, "pre-push")
	if err := os.WriteFile(hook, []byte(hookScript(block)), 0o755); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(dir, "bin")
	_ = os.Mkdir(bin, 0o755)
	if haveSpecpin {
		fake := "#!/bin/sh\nexit " + string(rune('0'+verifyExit)) + "\n"
		_ = os.WriteFile(filepath.Join(bin, "specpin"), []byte(fake), 0o755)
	}
	cmd := exec.Command(sh, hook)
	cmd.Env = append([]string{"PATH=" + bin}, env...)
	out, _ := cmd.CombinedOutput()
	return cmd.ProcessState.ExitCode(), string(out)
}

func TestHookWithoutSpecpinOnPath(t *testing.T) {
	if code, out := runHook(t, true, false, 0); code != 1 || !strings.Contains(out, "SPECPIN_SKIP_HOOK=1") {
		t.Errorf("block: got %d %q", code, out)
	}
	if code, _ := runHook(t, true, false, 0, "SPECPIN_SKIP_HOOK=1"); code != 0 {
		t.Errorf("block with skip: got %d", code)
	}
	if code, out := runHook(t, false, false, 0); code != 0 || !strings.Contains(out, "skipped") {
		t.Errorf("warn: got %d %q", code, out)
	}
}

func TestHookStillBlocksOnDriftOnly(t *testing.T) {
	for verify, want := range map[int]int{0: 0, 1: 0, 2: 0, 3: 1} {
		if code, _ := runHook(t, true, true, verify); code != want {
			t.Errorf("block, verify %d: got %d, want %d", verify, code, want)
		}
		if code, _ := runHook(t, false, true, verify); code != 0 {
			t.Errorf("warn, verify %d: got %d, want 0", verify, code)
		}
	}
}
