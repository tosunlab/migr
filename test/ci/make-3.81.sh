#!/usr/bin/env bash
# Builds GNU Make 3.81, the make macOS ships, so a Linux CI leg holds the Makefile to it on every pull
# request without waiting on a macOS runner (#69). Two things stop 3.81 building as released, each
# measured. Its bundled glob is skipped for an interface version check today's glibc fails, leaving an
# undefined __alloca; accepting any newer interface is the patch. And GCC 15 compiles C23 by default,
# where its K&R declarations are errors (ar_scan's callback on GCC 15 at ubuntu-26.04, getcwd on GCC
# 16); it is built as the gnu89 it was written in, with -fpermissive keeping what newer compilers made
# errors warnings again. Built and run with GCC 13 and GCC 16.
#
#   $1   where to install, which gets bin/make
set -euo pipefail

prefix=${1:?usage: make-3.81.sh <prefix>}
tarball=make-3.81.tar.gz
sha256=16b77de9f013bcd536b7bc1efbe314223aedfe250f9063e33cbb4dfd347215a2

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
cd "$work"

curl -fsSL --retry 3 "https://ftp.gnu.org/gnu/make/$tarball" -o "$tarball"
echo "$sha256  $tarball" | sha256sum --check --quiet

tar xzf "$tarball"
cd make-3.81
sed -i 's/_GNU_GLOB_INTERFACE_VERSION == GLOB_INTERFACE_VERSION/_GNU_GLOB_INTERFACE_VERSION >= GLOB_INTERFACE_VERSION/' glob/glob.c

./configure --prefix="$prefix" CFLAGS="-O2 -std=gnu89 -fpermissive" >/dev/null
make >/dev/null
make install >/dev/null

"$prefix/bin/make" --version | head -1
