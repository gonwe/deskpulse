#!/usr/bin/env bash
# Optional standalone SDK build helper when Gradle is not installed locally.
# Requires JDK 17 + Android SDK Platform 35 + Build Tools 35.0.0.
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
SDK_DIR="${ANDROID_SDK_ROOT:-${ANDROID_HOME:-$HOME/.local/share/moto-display/sdk}}"
JAVA_HOME="${JAVA_HOME:-/usr/lib/jvm/java-17-openjdk}"

if [ -d "$SDK_DIR/build-tools/35.0.0" ]; then
  BT="$SDK_DIR/build-tools/35.0.0"
else
  BT="$SDK_DIR/android-15"
fi

if [ -f "$SDK_DIR/platforms/android-35/android.jar" ]; then
  ANDROID_JAR="$SDK_DIR/platforms/android-35/android.jar"
else
  ANDROID_JAR="$SDK_DIR/android-35/android.jar"
fi

if [ ! -f "$ANDROID_JAR" ] || [ ! -x "$BT/aapt2" ]; then
  echo "Android SDK 35 not found under $SDK_DIR" >&2
  exit 1
fi

OUT="$ROOT/android/app/build/sdk-out"
rm -rf "$OUT"
mkdir -p "$OUT/res-compiled" "$OUT/gen" "$OUT/classes" "$OUT/dex"

# 1. Compile and link resources with aapt2 (inject package attr into temp manifest for standalone aapt2)
sed 's/<manifest /<manifest package="io.github.deskpulse.app" /' \
  "$ROOT/android/app/src/main/AndroidManifest.xml" > "$OUT/AndroidManifest.xml"
"$BT/aapt2" compile --dir "$ROOT/android/app/src/main/res" -o "$OUT/res.zip"
"$BT/aapt2" link \
  -I "$ANDROID_JAR" \
  --manifest "$OUT/AndroidManifest.xml" \
  -A "$ROOT/android/app/src/main/assets" \
  --java "$OUT/gen" \
  --min-sdk-version 28 \
  --target-sdk-version 35 \
  --version-code 1 \
  --version-name "0.1.0" \
  --package-id 0x7f \
  -o "$OUT/unaligned.apk" \
  "$OUT/res.zip"

# 2. Compile Java sources
"$JAVA_HOME/bin/javac" --release 17 -cp "$ANDROID_JAR" -d "$OUT/classes" \
  "$OUT/gen/io/github/deskpulse/app/R.java" \
  "$ROOT"/android/app/src/main/java/io/github/deskpulse/app/*.java

# 3. Dex classes
CLASS_FILES=()
while IFS= read -r -d '' f; do CLASS_FILES+=("$f"); done < <(find "$OUT/classes" -name '*.class' -print0)
"$BT/d8" --min-api 28 --lib "$ANDROID_JAR" --output "$OUT/dex" "${CLASS_FILES[@]}"

# 4. Pack classes.dex, align, and sign with local debug keystore (never committed)
(cd "$OUT/dex" && zip -q "$OUT/unaligned.apk" classes.dex)
"$BT/zipalign" -f 4 "$OUT/unaligned.apk" "$OUT/deskpulse-debug.apk"

KEYSTORE="${HOME}/.android/debug.keystore"
if [ ! -f "$KEYSTORE" ]; then
  mkdir -p "${HOME}/.android"
  "$JAVA_HOME/bin/keytool" -genkeypair -v -keystore "$KEYSTORE" \
    -storepass android -alias androiddebugkey -keypass android \
    -keyalg RSA -keysize 2048 -validity 10000 \
    -dname "CN=Android Debug,O=Android,C=US" >/dev/null 2>&1
fi
"$BT/apksigner" sign --ks "$KEYSTORE" --ks-pass pass:android --key-pass pass:android "$OUT/deskpulse-debug.apk"

echo "Built APK: $OUT/deskpulse-debug.apk"
if [ "${1:-}" = "--install" ]; then
  adb install -r "$OUT/deskpulse-debug.apk"
fi
