#!/bin/sh
# Build the Drift binary for every supported OS and CPU into dist/.
# (Not bin/: a plugin's bin/ is put on the user's PATH as commands, which these aren't.)
# Uses a local Go toolchain if there is one, otherwise Go in Docker. The Go version is pinned and
# VCS stamping is off, so a rebuild gives the same bytes; CI rebuilds and checks dist/ matches the source.
set -e
cd "$(dirname "$0")"
GO_VERSION=1.24.13
targets="darwin/arm64 darwin/amd64 linux/amd64 linux/arm64 windows/amd64 windows/arm64"
script='for t in '"$targets"'; do
  os=${t%/*}; arch=${t#*/}; ext=; [ "$os" = windows ] && ext=.exe
  CGO_ENABLED=0 GOFLAGS=-buildvcs=false GOOS=$os GOARCH=$arch go build -trimpath -ldflags "-s -w" -o "dist/drift-$os-$arch$ext" .
  echo "built dist/drift-$os-$arch$ext"
done'
if command -v go >/dev/null 2>&1; then
  case "$(go version)" in
    *"go$GO_VERSION "*) ;;
    *) echo "warning: $(go version); dist/ is built with go$GO_VERSION" >&2 ;;
  esac
  sh -c "$script"
else
  docker run --rm -v "$PWD":/src -w /src "golang:$GO_VERSION" sh -c "$script"
fi
