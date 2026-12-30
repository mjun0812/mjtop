# mjtop

A terminal monitor for NVIDIA GPUs, CPU cores, and processes on Linux x86-64.

![mjtop showing two GPUs, 16 CPU cores, and both process tables](docs/screenshot.png)

## Run

Download `mjtop-linux-amd64` and `SHA256SUMS` from [Releases](https://github.com/mjun0812/mjtop/releases).

```sh
sha256sum -c SHA256SUMS
chmod +x mjtop-linux-amd64
./mjtop-linux-amd64
```

Click a column header to sort. Use `Tab` to switch tables, `h` for help, and `q` to quit.

## Build

Use Go 1.25 or later. Copy the resulting binary to the Linux host and run `./mjtop`.

```sh
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -o mjtop .
```

## Update the NVIDIA driver table

```sh
git clone --bare https://github.com/NVIDIA/open-gpu-kernel-modules.git ../nvidia.git  # First time only
git -C ../nvidia.git fetch --tags origin
python3 tools/nvidia-abi/generate.py ../nvidia.git
```

Rebuild mjtop after updating the table.

## Release

Push a tag such as `v1.2.3` to publish the Linux binary and its checksum after CI passes.
