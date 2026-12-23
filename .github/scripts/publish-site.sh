#!/bin/sh
# Copies the website source into a checkout of the live site repository.
# Usage: publish-site.sh SOURCE LIVE
# Keeps README.md, .nojekyll and media/ of the live repository as they are.
set -eu

src=${1:?source folder}
live=${2:?live checkout}

[ -f "$src/index.html" ] || { echo "no index.html in $src" >&2; exit 1; }
[ -d "$live/.git" ] || { echo "$live is not a git checkout" >&2; exit 1; }

# Stop before publishing a page that points at a video the live site does not have.
for file in $(grep -oE 'media/[A-Za-z0-9._-]+' "$src/index.html" | sort -u); do
  [ -f "$live/$file" ] || { echo "the live repository has no $file" >&2; exit 1; }
done

find "$live" -mindepth 1 -maxdepth 1 \
  ! -name .git ! -name .nojekyll ! -name README.md ! -name media \
  -exec rm -rf {} +
cp -R "$src/." "$live/"
