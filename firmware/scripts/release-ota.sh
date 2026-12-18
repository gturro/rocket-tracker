#!/usr/bin/env bash
set -euo pipefail

if [[ $# -ne 1 || ! "$1" =~ ^[1-9][0-9]*$ || ${#1} -gt 10 ]]; then
    echo "Usage: $0 <firmware-version (1..4294967295)>" >&2
    exit 1
fi
version="$1"
if (( version > 4294967295 )); then
    echo "ERROR: Firmware version exceeds 4294967295" >&2
    exit 1
fi

firmware_dir="$(cd "$(dirname "$0")/.." && pwd)"
repo_dir="$(cd "$firmware_dir/.." && pwd)"
config="$firmware_dir/secrets/config.h"
image="$firmware_dir/.pio/build/esp32-c3/firmware.bin"
release_root="$repo_dir/ota-releases"

if [[ ! -f "$config" || -L "$config" ]]; then
    echo "ERROR: Expected a regular secrets/config.h file" >&2
    exit 1
fi
if command -v pio >/dev/null 2>&1; then
    pio_cmd="$(command -v pio)"
elif [[ -x "$HOME/.platformio/penv/bin/pio" ]]; then
    pio_cmd="$HOME/.platformio/penv/bin/pio"
else
    echo "ERROR: PlatformIO CLI not found" >&2
    exit 1
fi
if command -v shasum >/dev/null 2>&1; then
    hash_cmd=(shasum -a 256)
elif command -v sha256sum >/dev/null 2>&1; then
    hash_cmd=(sha256sum)
else
    echo "ERROR: shasum or sha256sum is required" >&2
    exit 1
fi

umask 077
lock="$firmware_dir/.ota-release.lock"
if ! mkdir "$lock" 2>/dev/null; then
    echo "ERROR: Another release is in progress or the release lock exists: $lock" >&2
    exit 1
fi
config_tmp=""
image_tmp=""
version_tmp=""
cleanup() {
    [[ -z "$config_tmp" ]] || rm -f -- "$config_tmp"
    [[ -z "$image_tmp" ]] || rm -f -- "$image_tmp"
    [[ -z "$version_tmp" ]] || rm -f -- "$version_tmp"
    rmdir "$lock"
}
trap cleanup EXIT

if ! awk '
    /^[[:space:]]*#[[:space:]]*define[[:space:]]+OTA_AUTHENTICATED([[:space:]]|$)/ {
        count++
        if ($0 ~ /^[[:space:]]*#[[:space:]]*define[[:space:]]+OTA_AUTHENTICATED[[:space:]]+1[[:space:]]*(\/\/.*)?$/) valid++
    }
    END { exit count == 1 && valid == 1 ? 0 : 1 }
' "$config"; then
    echo "ERROR: Configure #define OTA_AUTHENTICATED 1 in secrets/config.h" >&2
    exit 1
fi

if ! awk '
    /^[[:space:]]*#[[:space:]]*define[[:space:]]+(OTA_MANIFEST_URL|OTA_CA_CERT|API_DEVICE_TOKEN)[[:space:]]+(""|"CHANGE_ME")[[:space:]]*(\/\/.*)?$/ ||
    /^[[:space:]]*(inline[[:space:]]+)?constexpr[[:space:]]+const[[:space:]]+char[[:space:]]*\*[[:space:]]*(OTA_MANIFEST_URL|OTA_CA_CERT|API_DEVICE_TOKEN)[[:space:]]*=[[:space:]]*(""|"CHANGE_ME")[[:space:]]*;[[:space:]]*(\/\/.*)?$/ { invalid = 1 }
    END { exit invalid ? 1 : 0 }
' "$config"; then
    echo "ERROR: Configure the OTA manifest URL, CA certificate and API device token" >&2
    exit 1
fi

if ! device_id="$(awk '
    /^[[:space:]]*#[[:space:]]*define[[:space:]]+API_DEVICE_ID([[:space:]]|$)/ ||
    /^[[:space:]]*(inline[[:space:]]+)?constexpr[[:space:]]+const[[:space:]]+char[[:space:]]*\*[[:space:]]*API_DEVICE_ID([[:space:]]|=)/ { declarations++ }
    /^[[:space:]]*#[[:space:]]*define[[:space:]]+API_DEVICE_ID[[:space:]]+"/ ||
    /^[[:space:]]*(inline[[:space:]]+)?constexpr[[:space:]]+const[[:space:]]+char[[:space:]]*\*[[:space:]]*API_DEVICE_ID[[:space:]]*=[[:space:]]*"/ {
        line = $0
        sub(/^[^"]*"/, "", line)
        if (line !~ /^[^"\\]+"[[:space:]]*;?[[:space:]]*(\/\/.*)?$/) exit 1
        sub(/".*$/, "", line)
        id = line
        count++
    }
    END {
        if (declarations != 1 || count != 1 || id == "" || id == "CHANGE_ME") exit 1
        print id
    }
' "$config")"; then
    echo "ERROR: API_DEVICE_ID must be one nonempty, unescaped string literal in secrets/config.h" >&2
    exit 1
fi

device_key="$(printf '%s' "$device_id" | "${hash_cmd[@]}" | awk '{print $1}')"
release_dir="$release_root/$device_key"
if [[ -L "$release_root" || -L "$release_dir" ]]; then
    echo "ERROR: Release directories must not be symbolic links" >&2
    exit 1
fi
mkdir -p "$release_dir"

target="$release_dir/$version.bin"
if [[ -e "$target" || -L "$target" ]]; then
    echo "ERROR: Firmware version already exists; published images are immutable" >&2
    exit 1
fi
if [[ -e "$release_dir/version.txt" || -L "$release_dir/version.txt" ]]; then
    if [[ ! -f "$release_dir/version.txt" || -L "$release_dir/version.txt" ]]; then
        echo "ERROR: Invalid published version file" >&2
        exit 1
    fi
    current="$(cat "$release_dir/version.txt")"
    if [[ ! "$current" =~ ^[1-9][0-9]*$ || ${#current} -gt 10 ]] ||
       (( current > 4294967295 || version <= current )); then
        echo "ERROR: Requested version must be newer than the published version" >&2
        exit 1
    fi
fi

config_tmp="$(mktemp "$firmware_dir/secrets/.ota-config.XXXXXX")"
cp -p "$config" "$config_tmp"
if ! awk -v version="$version" '
    /^[[:space:]]*#[[:space:]]*define[[:space:]]+OTA_FIRMWARE_VERSION([[:space:]]|$)/ ||
    /^[[:space:]]*(inline[[:space:]]+)?constexpr[[:space:]]+(const[[:space:]]+)?(int|unsigned|uint32_t|std::uint32_t)[[:space:]]+OTA_FIRMWARE_VERSION([[:space:]]|=)/ { declarations++ }
    /^[[:space:]]*#[[:space:]]*define[[:space:]]+OTA_FIRMWARE_VERSION[[:space:]]+[0-9]+[[:space:]]*(\/\/.*)?$/ ||
    /^[[:space:]]*(inline[[:space:]]+)?constexpr[[:space:]]+(const[[:space:]]+)?(int|unsigned|uint32_t|std::uint32_t)[[:space:]]+OTA_FIRMWARE_VERSION[[:space:]]*=[[:space:]]*[0-9]+[[:space:]]*;[[:space:]]*(\/\/.*)?$/ {
        if ($0 ~ /^[[:space:]]*(inline[[:space:]]+)?constexpr[[:space:]]+(const[[:space:]]+)?int[[:space:]]+OTA_FIRMWARE_VERSION/ && version > 2147483647) exit 1
        pos = index($0, "OTA_FIRMWARE_VERSION") + length("OTA_FIRMWARE_VERSION")
        before = substr($0, 1, pos - 1)
        after = substr($0, pos)
        sub(/[0-9]+/, version, after)
        $0 = before after
        count++
    }
    { print }
    END { if (declarations != 1 || count != 1) exit 1 }
' "$config" > "$config_tmp"; then
    echo "ERROR: OTA_FIRMWARE_VERSION must be one compatible decimal integer definition in secrets/config.h" >&2
    exit 1
fi
mv -f -- "$config_tmp" "$config"
config_tmp=""
config_hash="$("${hash_cmd[@]}" "$config" | awk '{print $1}')"

echo "Building firmware version $version"
if ! "$pio_cmd" run -d "$firmware_dir" -e esp32-c3; then
    echo "ERROR: Firmware build failed; release not published" >&2
    exit 1
fi
if [[ "$config_hash" != "$("${hash_cmd[@]}" "$config" | awk '{print $1}')" ]]; then
    echo "ERROR: Firmware configuration changed during the build; release not published" >&2
    exit 1
fi
if [[ ! -f "$image" || -L "$image" ]]; then
    echo "ERROR: Build did not produce a regular firmware image" >&2
    exit 1
fi
size="$(wc -c < "$image" | tr -d '[:space:]')"
if (( size == 0 || size > 1966080 )); then
    echo "ERROR: Firmware image does not fit in an OTA slot" >&2
    exit 1
fi

image_tmp="$(mktemp "$release_dir/.firmware.XXXXXX")"
cp "$image" "$image_tmp"
ln "$image_tmp" "$target"
rm -f -- "$image_tmp"
image_tmp=""
version_tmp="$(mktemp "$release_dir/.version.XXXXXX")"
printf '%s\n' "$version" > "$version_tmp"
if ! mv -f -- "$version_tmp" "$release_dir/version.txt"; then
    echo "ERROR: Version marker was not published; inspect the staged $version.bin before retrying" >&2
    exit 1
fi
version_tmp=""

echo "Published firmware version $version in $release_dir"