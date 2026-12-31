# mjtop

A terminal monitor for GPUs, CPU cores, and processes. It runs on Linux x86-64 with NVIDIA GPUs and on Macs with Apple Silicon.

<table>
  <tr>
    <th width="50%">Linux</th>
    <th width="50%">macOS</th>
  </tr>
  <tr>
    <td><a href="docs/screenshot.png"><img src="docs/screenshot.png" alt="mjtop showing two GeForce RTX 4090 GPUs, 16 CPU cores and both process tables"></a></td>
    <td><a href="docs/screenshot-macos.png"><img src="docs/screenshot-macos.png" alt="mjtop showing the Apple M5 GPU, 10 CPU cores and both process tables"></a></td>
  </tr>
</table>

## Install

### Linux

Download `mjtop-linux-amd64` and `SHA256SUMS` from the [latest release](https://github.com/mjun0812/mjtop/releases/latest) or use the GitHub CLI after signing in.

```sh
gh release download -R mjun0812/mjtop -p mjtop-linux-amd64 -p SHA256SUMS
```

On the Linux host, run these commands in the download directory.

```sh
sha256sum --ignore-missing -c SHA256SUMS && install -Dm755 mjtop-linux-amd64 ~/.local/bin/mjtop
~/.local/bin/mjtop
```

### macOS

Download `mjtop-darwin-arm64` and `SHA256SUMS` from the [latest release](https://github.com/mjun0812/mjtop/releases/latest) or use the GitHub CLI after signing in.

```sh
gh release download -R mjun0812/mjtop -p mjtop-darwin-arm64 -p SHA256SUMS
```

Run these commands in the download directory.

```sh
shasum -a 256 --ignore-missing -c SHA256SUMS && mkdir -p ~/.local/bin && install -m755 mjtop-darwin-arm64 ~/.local/bin/mjtop
~/.local/bin/mjtop
```

The binary is not notarized, so macOS blocks it if you downloaded it with a browser. Allow it with `xattr -d com.apple.quarantine ~/.local/bin/mjtop`.

mjtop doesn't need root. Without it, `CPU%` reads low for processes of other users, because macOS only gives root their exact CPU time.

## Use

Press `1`, `2`, or `3` or click a tab to change the lower table. `Tab` moves focus between the GPU table and the lower table. Click a column header to sort, press `/` to filter, `h` for help, and `q` to quit.

| Key | View | Lower table | Left history plot |
| --- | --- | --- | --- |
| `1` | Main | All processes | CPU, memory and swap |
| `2` | I/O | Storage reads and writes per process | Sum of rates for all readable processes |
| `3` | Network | Traffic per interface | RX and TX for the interface selected with `↑` or `↓` |

Columns ending in `/s` show bytes per second. `I/O/s` adds reads and writes. The other transfer columns show cumulative bytes. `K`, `M` and `G` mean KiB, MiB and GiB. `Link` shows the reported link speed in bits per second, when available. The address column shows IPv4.

Each tab collects its own counters only while open. Rates need two samples. `N/A` means a value is unavailable, for example when the OS restricts access to another user's process. The I/O plot covers processes readable in consecutive samples, including those outside the current filter. It can miss short-lived processes or include work attributed to a parent, so it can differ from physical disk throughput. The two directions share a scale based on the visible peak.

On Linux, mjtop retries permission-denied I/O counters every five seconds. Press `r` to retry immediately.

On Linux, mjtop runs `getent passwd` in the background for process owners it can't identify locally, including LDAP users. The `USER` column shows the numeric UID until a name is available. Press `r` to refresh cached names and retry unresolved UIDs.

[Development and release instructions](docs/development.md)
