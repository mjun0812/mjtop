# mjtop

Linux x86-64向けのNVIDIA GPU・CPU・プロセスモニター。

![mjtopでGPU 2枚、CPU 16コア、プロセス一覧を表示した例](docs/screenshot.png)

## ビルドと起動

Go 1.25以降でビルドし、監視先に`mjtop`をコピーして`./mjtop`で起動します。

```sh
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -o mjtop .
```

`Tab`で表を切り替え、列見出しをクリックして並べ替えます。`h`でヘルプ、`q`で終了。

## NVIDIAドライバーの対応表を更新

```sh
git clone --bare https://github.com/NVIDIA/open-gpu-kernel-modules.git ../nvidia.git  # 初回のみ
git -C ../nvidia.git fetch --tags origin
python3 tools/nvidia-abi/generate.py ../nvidia.git
```

更新後は再ビルドしてください。
