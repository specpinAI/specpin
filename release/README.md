# specpin

specpin keeps what your team agreed and what your code does in step. This repo has only the builds, for macOS, Linux and Windows.

**macOS and Linux:**

```sh
curl -fsSL https://raw.githubusercontent.com/specpinAI/specpin-releases/main/install.sh | sh
```

It goes to `/usr/local/bin`. To put it somewhere else, set `SPECPIN_INSTALL_DIR` for the `sh` at the end: `| SPECPIN_INSTALL_DIR=~/bin sh`.

**Windows,** in PowerShell:

```powershell
irm https://raw.githubusercontent.com/specpinAI/specpin-releases/main/install.ps1 | iex
```

Windows may warn the first time, because the program isn't signed yet.

Both scripts compare the download with `checksums.txt` first. You can also download an archive under [Releases](https://github.com/specpinAI/specpin-releases/releases) and unpack it yourself.

Then:

```sh
specpin login     # approve it in the browser
specpin whoami
```
