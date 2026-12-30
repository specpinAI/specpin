# Remove force: tasks

Details are in [IMPLEMENTATION.md](IMPLEMENTATION.md).

- [x] F1 The flag and its branches are gone
- [x] F1 "You're already logged in", exit 0, nothing changed
- [x] F1 Usage and golden file
- [x] F2 `TestLoginWhenAlreadyLoggedInSaysSo`
- [x] F2 `TestLoginForceFlagIsGone`
- [x] F2 The old test is replaced, `TestLoginSendsDeviceName` logs out in between, and the tests for an ended login and for no connection pass unchanged
- [x] F2 `go test -race ./...` passes on a Mac
- [ ] F2 CI passes on Linux, macOS and Windows
- [x] F3 README, plan, `docs/login`, `docs/login-leftover`, and the guide's `CLI.md` and `LEFTOVER-FIXES.md`
