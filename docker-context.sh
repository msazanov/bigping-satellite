#!/bin/sh
# Never send a working directory with paired state to the Docker builder.
set -eu
release=${1:?path to compiled releases}
context=${2:?new empty Docker context directory}
roots=${3:?trusted PEM bundle for HTTPS}
mkdir -m 700 "$context"
mkdir -m 700 "$context/state"
cp "$(dirname "$0")/Dockerfile" "$context/"
cp "$roots" "$context/ca-certificates.crt"
chmod 644 "$context/ca-certificates.crt"
for arch in amd64 arm64 armv7 386; do
    cp "$release/satellite-linux-$arch" "$context/"
done
