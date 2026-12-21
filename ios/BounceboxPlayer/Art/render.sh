#!/bin/sh
# Bakes the glowing drawings to PNGs in Resources/Assets.xcassets: the background and the
# cat at @3x, and the app icon, which is the same cat on app-icon.svg.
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

# The icon is 1024x1024 with no transparency, as iOS wants. The cat is scaled up from
# ramen-cat.svg, so there's only one drawing of it.
render_icon() { # output
  {
    printf '<!doctype html><style>body{margin:0}svg{display:block;position:absolute;left:0;top:0}'
    printf 'svg+svg{left:-1px;top:-14px;width:960px;height:960px;overflow:visible}</style>'
    cat app-icon.svg ramen-cat.svg
  } > "$tmp/icon.html"
  "$chrome" --headless --disable-gpu --user-data-dir="$tmp/profile" --hide-scrollbars \
    --force-device-scale-factor=1 --window-size=1100,1200 \
    --screenshot="$tmp/icon.png" "file://$tmp/icon.html" 2>/dev/null
  magick "$tmp/icon.png" -crop 1024x1024+0+0 +repage -alpha off -strip "$1"
}

assets=../Resources/Assets.xcassets
render background.svg 440 956 "$assets/Background.imageset/Background@3x.png"
render ramen-cat.svg 104 104 "$assets/RamenCat.imageset/RamenCat@3x.png"
render_icon "$assets/AppIcon.appiconset/AppIcon.png"
