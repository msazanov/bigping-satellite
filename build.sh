#!/bin/sh
set -eu
cd "$(dirname "$0")"
out=${1:?supply output directory}
mkdir -p "$out"
export CGO_ENABLED=0 GOARM=7
for target in linux/amd64 linux/arm64 linux/arm linux/386 windows/amd64 windows/arm64 darwin/amd64 darwin/arm64; do
    os=${target%/*}
    arch=${target#*/}
    name=satellite-$os-$arch
    if [ "$arch" = arm ]; then name=${name}v7; fi
    if [ "$os" = windows ]; then name=$name.exe; fi
    GOOS=$os GOARCH=$arch go build -buildvcs=false -trimpath -ldflags='-s -w' -o "$out/$name" .
    echo "$name"
done
