package gitx

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// hookMarker identifies a pre-push hook file as one SpecPin wrote, so
// install and uninstall can tell it apart from a hook someone else
// already had there.
const hookMarker = "# Written by SpecPin -- safe to remove with `specpin hook uninstall`."

// ErrForeignHook means a pre-push hook already exists at this path and
// it is not one SpecPin wrote.
var ErrForeignHook = errors.New("a pre-push hook already exists here that SpecPin did not write; pass --force to overwrite it")

// HooksDir returns the directory git looks in for hooks in root,
// respecting core.hooksPath.
func HooksDir(root string) (string, error) {
	out, err := run(root, "rev-parse", "--git-path", "hooks")
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(out) {
		out = filepath.Join(root, out)
	}
	return out, nil
}

// prePushPath returns root's pre-push hook path.
func prePushPath(root string) (string, error) {
	dir, err := HooksDir(root)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "pre-push"), nil
}

// hookScript is the pre-push hook's content. It is always a plain `sh`
// script, even on Windows: Git for Windows runs hooks through its own
// bundled shell regardless of the host OS, never through cmd.exe or
// PowerShell. Warn-only mode always exits 0 after running verify;
// block mode fails the push only on verify's exit code 3 (something
// changed, moved, missing or stale) -- a real error (1) or a usage
// mistake (2) never blocks a push on its own. A specpin that isn't on
// PATH is different: the check can't run at all, so block mode stops the
// push unless SPECPIN_SKIP_HOOK=1, and warn-only mode says it was skipped.
func hookScript(block bool) string {
	var b strings.Builder
	b.WriteString("#!/bin/sh\n")
	b.WriteString(hookMarker + "\n")
	b.WriteString("if ! command -v specpin >/dev/null 2>&1; then\n")
	if block {
		b.WriteString("  if [ \"$SPECPIN_SKIP_HOOK\" = \"1\" ]; then\n")
		b.WriteString("    echo \"specpin isn't on your PATH; SPECPIN_SKIP_HOOK=1, so pushing without the drift check.\" >&2\n")
		b.WriteString("    exit 0\n")
		b.WriteString("  fi\n")
		b.WriteString("  echo \"This repo's pre-push hook runs specpin, but specpin isn't on your PATH.\" >&2\n")
		b.WriteString("  echo \"Install specpin, or push once without the check: SPECPIN_SKIP_HOOK=1 git push\" >&2\n")
		b.WriteString("  exit 1\n")
	} else {
		b.WriteString("  echo \"specpin isn't on your PATH, so the drift check was skipped.\" >&2\n")
		b.WriteString("  exit 0\n")
	}
	b.WriteString("fi\n")
	b.WriteString("specpin verify --quiet\n")
	if block {
		b.WriteString("if [ \"$?\" -eq 3 ]; then\n  exit 1\nfi\n")
	}
	b.WriteString("exit 0\n")
	return b.String()
}

// InstallHook writes a pre-push hook at root that runs
// `specpin verify --quiet`, warn-only unless block is set. It refuses
// if a pre-push hook already exists there that SpecPin did not write,
// unless force is set.
func InstallHook(root string, block, force bool) error {
	path, err := prePushPath(root)
	if err != nil {
		return err
	}
	if !force {
		if data, err := os.ReadFile(path); err == nil {
			if !strings.Contains(string(data), hookMarker) {
				return ErrForeignHook
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(hookScript(block)), 0o755)
}

// UninstallHook removes root's pre-push hook, but only if it is one
// SpecPin wrote. Removing a hook that was never installed is not an
// error.
func UninstallHook(root string) error {
	path, err := prePushPath(root)
	if err != nil {
		return err
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !strings.Contains(string(data), hookMarker) {
		return ErrForeignHook
	}
	return os.Remove(path)
}
