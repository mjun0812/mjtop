# Development

## Build

Use the Go version specified in [go.mod](../go.mod) or later.

For Linux, build on any system, copy the resulting binary to the Linux host and run `./mjtop`.

```sh
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -o mjtop .
```

For macOS, build on a Mac with Apple Silicon and the Xcode Command Line Tools. The collector calls system libraries through cgo.

```sh
go build -trimpath -o mjtop .
```

## Update the NVIDIA driver table

```sh
git clone --bare https://github.com/NVIDIA/open-gpu-kernel-modules.git ../nvidia.git  # First time only
git -C ../nvidia.git fetch --tags origin
python3 tools/nvidia-abi/generate.py ../nvidia.git
```

Rebuild mjtop after updating the table.

## Release

Push a tag such as `v1.2.3` to publish the Linux and macOS binaries and their checksums after CI passes.
