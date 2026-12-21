#!/bin/sh
# Bakes the two glowing drawings to @3x PNGs in Resources/Assets.xcassets.
# Only needed after editing the SVGs here. Needs Google Chrome (it draws the glows)
# and ImageMagick (brew install imagemagick).
set -eu
cd "$(dirname "$0")"
chrome="/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

render() { # svg, width, height, output
  {
    printf '<!doctype html><style>body{margin:0}svg{display:block}</style>'
    cat "$1"
  } > "$tmp/page.html"
  # The window is larger than the art (Chrome has a minimum width), so crop after.
  "$chrome" --headless --disable-gpu --user-data-dir="$tmp/profile" --hide-scrollbars \
    --default-background-color=00000000 --force-device-scale-factor=3 --window-size=600,1100 \
    --screenshot="$tmp/shot.png" "file://$tmp/page.html" 2>/dev/null
  magick "$tmp/shot.png" -crop "$(($2 * 3))x$(($3 * 3))+0+0" +repage -strip "$4"
}

assets=../Resources/Assets.xcassets
render background.svg 440 956 "$assets/Background.imageset/Background@3x.png"
render ramen-cat.svg 104 104 "$assets/RamenCat.imageset/RamenCat@3x.png"
