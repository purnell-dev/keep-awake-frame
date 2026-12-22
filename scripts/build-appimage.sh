#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT_DIR"

mkdir -p .tools release AppDir/usr/bin AppDir/usr/share/icons/hicolor/256x256/apps

if [ ! -x .tools/appimagetool-x86_64.AppImage ]; then
  curl -fsSL -o .tools/appimagetool-x86_64.AppImage     "https://github.com/AppImage/appimagetool/releases/download/continuous/appimagetool-x86_64.AppImage"
  chmod +x .tools/appimagetool-x86_64.AppImage
fi

if [ ! -f .tools/runtime-aarch64 ]; then
  curl -fsSL -o .tools/runtime-aarch64     "https://github.com/AppImage/type2-runtime/releases/download/continuous/runtime-aarch64"
  chmod +x .tools/runtime-aarch64
fi

echo "==> Running go vet..."
go vet ./...

echo "==> Cross-compiling static ARM64 binary..."
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build   -trimpath   -ldflags="-s -w"   -o AppDir/usr/bin/keep-awake-frame   ./cmd/keep-awake-frame

echo "==> Generating 256x256 PNG icon..."
python3 - <<'PY'
import math
from PIL import Image, ImageDraw

size = 256
img = Image.new("RGBA", (size, size), (0, 0, 0, 0))
draw = ImageDraw.Draw(img)

# Outer amber ring + dark badge
draw.ellipse((14, 14, size - 14, size - 14), fill=(41, 31, 13, 245), outline=(250, 184, 46, 255), width=14)
# Stylized VR visor silhouette
draw.rounded_rectangle((58, 92, 198, 166), radius=24, fill=(255, 217, 92, 255))
# Nose cutout
draw.ellipse((106, 146, 150, 186), fill=(41, 31, 13, 245))
# Glowing lens dots
draw.ellipse((86, 115, 112, 141), fill=(41, 31, 13, 245))
draw.ellipse((144, 115, 170, 141), fill=(41, 31, 13, 245))

img.save("AppDir/keep-awake-frame.png")
img.save("AppDir/usr/share/icons/hicolor/256x256/apps/keep-awake-frame.png")
PY

cp packaging/keep-awake-frame.desktop AppDir/keep-awake-frame.desktop
cp packaging/AppRun AppDir/AppRun
chmod +x AppDir/AppRun AppDir/usr/bin/keep-awake-frame

echo "==> Packaging KeepAwakeFrame-aarch64.AppImage..."
ARCH=aarch64 .tools/appimagetool-x86_64.AppImage   --appimage-extract-and-run   --runtime-file .tools/runtime-aarch64   AppDir   release/KeepAwakeFrame-aarch64.AppImage

chmod +x release/KeepAwakeFrame-aarch64.AppImage
sha256sum release/KeepAwakeFrame-aarch64.AppImage
file release/KeepAwakeFrame-aarch64.AppImage
