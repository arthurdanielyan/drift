#!/bin/sh
# Print the path of the Drift binary for this OS and CPU, or fail if there is none.
dir=$(dirname "$0")
case "$(uname -s)" in
  Darwin) os=darwin ;;
  Linux) os=linux ;;
  MINGW*|MSYS*|CYGWIN*) os=windows ;;
  *) exit 1 ;;
esac
case "$(uname -m)" in
  x86_64|amd64) arch=amd64 ;;
  arm64|aarch64) arch=arm64 ;;
  *) exit 1 ;;
esac
ext=
[ "$os" = windows ] && ext=.exe
bin="$dir/dist/drift-$os-$arch$ext"
[ -x "$bin" ] || exit 1
echo "$bin"
