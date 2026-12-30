# mjtop

A terminal monitor for NVIDIA GPUs, CPU cores, and processes on Linux x86-64.

![mjtop showing two GPUs, 16 CPU cores, and both process tables](docs/screenshot.png)

## Install

Download `mjtop-linux-amd64` and `SHA256SUMS` from the [latest release](https://github.com/mjun0812/mjtop/releases/latest) or use the GitHub CLI after signing in.

```sh
gh release download -R mjun0812/mjtop -p mjtop-linux-amd64 -p SHA256SUMS
```

On the Linux host, run these commands in the download directory.

```sh
sha256sum -c SHA256SUMS && install -Dm755 mjtop-linux-amd64 ~/.local/bin/mjtop
~/.local/bin/mjtop
```

Click a column header to sort. Use `Tab` to switch tables, `h` for help, and `q` to quit.

[Development and release instructions](docs/development.md)
