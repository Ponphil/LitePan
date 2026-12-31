#!/usr/bin/env bash
# 插件 .lpp 打包脚本的公共部分；调用方先 cd 到仓库根目录并 source 本文件。

lpp_build_binaries() {
  local staging="$1" plugin="$2"
  shift 2
  local platform goos goarch binary out
  for platform in "$@"; do
    goos="${platform%%-*}"
    goarch="${platform#*-}"
    binary="$plugin"
    if [ "$goos" = "windows" ]; then
      binary="$binary.exe"
    fi
    out="$staging/bin/$platform/$binary"
    mkdir -p "$(dirname "$out")"
    GOOS="$goos" GOARCH="$goarch" CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" \
      -o "$out" "./plugins/$plugin"
  done
}

lpp_build_standard_plugin() {
  local staging="$1" plugin="$2"
  lpp_build_binaries "$staging" "$plugin" darwin-arm64 linux-amd64 linux-arm64 windows-amd64
}

lpp_build_ffmpeg_plugin() {
  local staging="$1" plugin="$2" platform="$3"
  local ffmpeg_name ffmpeg_sha
  case "$platform" in
    linux-amd64) ffmpeg_name=ffmpeg-linux-x64.gz; ffmpeg_sha=bfe8a8fc511530457b528c48d77b5737527b504a3797a9bc4866aeca69c2dffa ;;
    linux-arm64) ffmpeg_name=ffmpeg-linux-arm64.gz; ffmpeg_sha=754a678672298bc68156adff58aa7385a592c2b30b1d0ae8750c45c915c4bac0 ;;
    darwin-arm64) ffmpeg_name=ffmpeg-darwin-arm64.gz; ffmpeg_sha=8923876afa8db5585022d7860ec7e589af192f441c56793971276d450ed3bbfa ;;
    darwin-amd64) ffmpeg_name=ffmpeg-darwin-x64.gz; ffmpeg_sha=929b375c1182d956c51f7ac25e0b2b0411fb01f6f407aa15c9758efeb4242106 ;;
    *) echo "unknown platform: $platform" >&2; exit 1 ;;
  esac
  lpp_build_binaries "$staging" "$plugin" "$platform"
  mkdir -p "$staging/ffmpeg"

  local cache="${FFMPEG_CACHE_DIR:-${TMPDIR:-/tmp}/litepan-ffmpeg-cache}"
  mkdir -p "$cache"
  local cached="$cache/$ffmpeg_name"
  if [ ! -f "$cached" ]; then
    curl -fsSL --retry 3 -o "$cached.part" \
      "https://github.com/eugeneware/ffmpeg-static/releases/download/b6.1.1/$ffmpeg_name"
    mv "$cached.part" "$cached"
  fi
  python3 - "$cached" "$ffmpeg_sha" <<'PY'
import hashlib
import sys
from pathlib import Path

path = Path(sys.argv[1])
actual = hashlib.sha256(path.read_bytes()).hexdigest()
if actual != sys.argv[2]:
    raise SystemExit(f"ffmpeg checksum mismatch: {actual}")
PY
  cp "$cached" "$staging/ffmpeg/$platform.gz"
}

lpp_copy_layout() {
  local staging="$1" plugin="$2" ui_source="${3:-}"
  cp "./plugins/$plugin/manifest.json" "$staging/manifest.json"
  cp "./plugins/$plugin/README.md" "$staging/README.md"
  if [ -f "./plugins/$plugin/logo.png" ]; then
    cp "./plugins/$plugin/logo.png" "$staging/logo.png"
  fi
  mkdir -p "$staging/ui"
  if [ -n "$ui_source" ]; then
    cp -R "./plugins/$plugin/$ui_source/." "$staging/ui/"
  fi
}

lpp_set_executables() {
  local staging="$1" plugin="$2"
  shift 2
  python3 - "$staging/manifest.json" "$plugin" "$@" <<'PY'
import json
import sys
from pathlib import Path

target = Path(sys.argv[1])
plugin = sys.argv[2]
manifest = json.loads(target.read_text())
manifest["executables"] = {
    platform: f"bin/{platform}/{plugin}{'.exe' if platform.startswith('windows-') else ''}"
    for platform in sys.argv[3:]
}
target.write_text(json.dumps(manifest, ensure_ascii=False, indent=2) + "\n")
PY
}

lpp_package() {
  local staging="$1" zip_date="$2" dev_platform="${3:-}"
  python3 - "$staging" "$zip_date" "$dev_platform" <<'PY'
import json
import pathlib
import re
import sys
import zipfile

staging = pathlib.Path(sys.argv[1])
year, month, day = (int(value) for value in sys.argv[2].split("-"))
dev_platform = sys.argv[3]
manifest = json.loads((staging / "manifest.json").read_text())
plugin, version = manifest["id"], manifest["version"]
minimum = manifest.get("min_host_version", "").removeprefix("v")
version_pattern = r"[0-9]+\.[0-9]+(\.[0-9]+)?"
if not re.fullmatch(r"[a-z0-9][a-z0-9._-]{1,63}", plugin) or not re.fullmatch(version_pattern, version):
    raise SystemExit("插件 ID 或版本号不合法")
if minimum and not re.fullmatch(version_pattern, minimum):
    raise SystemExit("主程序最低版本号不合法")
folder = f"v{version}插件(需主程序v{minimum}版本及以上)" if minimum else version
directory = pathlib.Path("dist") / folder
name = f"{plugin}-{version}"
if dev_platform:
    directory /= "dev"
    name += f"-{dev_platform}"
directory.mkdir(parents=True, exist_ok=True)
output = directory / f"{name}.lpp"
with zipfile.ZipFile(output, "w", compression=zipfile.ZIP_DEFLATED, compresslevel=9) as archive:
    for path in sorted(staging.rglob("*")):
        if not path.is_file():
            continue
        relative = path.relative_to(staging).as_posix()
        info = zipfile.ZipInfo(relative, date_time=(year, month, day, 0, 0, 0))
        info.compress_type = zipfile.ZIP_DEFLATED
        executable = relative.startswith("bin/") or relative.startswith("ffmpeg/")
        info.external_attr = (0o100755 if executable else 0o100644) << 16
        archive.writestr(info, path.read_bytes())
if output.stat().st_size > 64 << 20:
    raise SystemExit(f"package exceeds 64 MiB: {output.stat().st_size}")
print(f"built {output} ({output.stat().st_size / 1048576:.1f} MiB)")
PY
  if [ -z "$dev_platform" ]; then
    cp plugins/README.md dist/插件说明.txt
  fi
}
