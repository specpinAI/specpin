# Module 3: Pre-push hook (C6)

**Files:** `internal/gitx/hook.go`, `internal/gitx/hook_test.go`

A push went through unchecked when `specpin` wasn't on the PATH, even with `--block`. Now a blocking hook stops the push and says what to do. `SPECPIN_SKIP_HOOK=1 git push` lets one through. A hook that only warns says that the check was skipped.

**Hooks that are already installed keep the old script** until someone runs `specpin hook install` again.

**Done when:** the new tests pass, and so do the old ones.

## Different from the guide

- **The tests are in `hook_test.go`**, next to the other hook tests.
