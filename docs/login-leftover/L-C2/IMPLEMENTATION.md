# L-C2: `specpin version` works

**Files:** none changed

**Already there.** `specpin version` and `specpin --version` are in `cmd/specpin/main.go` and in the usage text. They print the name too: `specpin 0.1.0-dev`. That stays, because the install scripts print it as "Installed specpin 0.1.0 in …". No golden file changed.

Checked with a normal build (`specpin 0.1.0-dev`) and with a local snapshot (`specpin 0.0.0-SNAPSHOT-<commit>`).

**Done when:** `./specpin version` prints `0.1.0-dev`, and a snapshot build prints the snapshot version.
