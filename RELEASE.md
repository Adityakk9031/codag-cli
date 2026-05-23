# Release

Releases are cut from git tags that start with `v`.

```bash
git tag v0.1.5
git push origin v0.1.5
```

The tag push runs `.github/workflows/release.yml`, which builds Linux, macOS,
and Windows binaries with GoReleaser and publishes checksums.

Keep the installer URLs pointed at the repo scripts:

- `https://codag.ai/install.sh` -> `install.sh`

Users install or upgrade on macOS/Linux/WSL with:

```bash
curl -fsSL https://codag.ai/install.sh | sh
```

The installed binary can check for new releases with:

```bash
codag update
```
