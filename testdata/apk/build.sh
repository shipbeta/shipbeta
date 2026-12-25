#!/usr/bin/env bash
# Rebuilds the tiny test APKs. Needs the Android SDK and a JDK.
# They are signed with a new key that is discarded afterwards. All APKs from one
# run share it, so classic-1 can be updated to classic-2 on a phone.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
sdk=${ANDROID_HOME:-$HOME/Library/Android/sdk}
bt=$sdk/build-tools/${BUILD_TOOLS:-36.0.0}
jar=$sdk/platforms/${PLATFORM:-android-36}/android.jar
work=$(mktemp -d); trap 'rm -rf "$work"' EXIT

keytool -genkeypair -keystore "$work/k.jks" -storepass testpass -keypass testpass -alias k \
  -dname "CN=shipbeta test" -keyalg RSA -keysize 2048 -validity 10000 2>/dev/null
mkdir -p "$work/src/dev/shipbeta/sample" "$work/cls"
cat > "$work/src/dev/shipbeta/sample/Main.java" <<'J'
package dev.shipbeta.sample;
public class Main extends android.app.Activity {
  @Override protected void onCreate(android.os.Bundle b) {
    super.onCreate(b);
    android.widget.TextView t = new android.widget.TextView(this);
    t.setText("ShipBeta test build"); t.setTextSize(24); t.setGravity(17);
    setContentView(t);
  }
}
J
javac -nowarn --release 11 -cp "$jar" -d "$work/cls" "$work/src/dev/shipbeta/sample/Main.java"
"$bt/d8" --release --min-api 24 --lib "$jar" --output "$work" "$work"/cls/dev/shipbeta/sample/*.class

build() { # output, resource dir, package, version code, version name, min SDK
  local d=$work/$1; mkdir -p "$d"
  sed -e "s/@PKG@/$3/" "$here/AndroidManifest.xml" > "$d/AndroidManifest.xml"
  "$bt/aapt2" compile --dir "$here/$2" -o "$d/res.zip"
  "$bt/aapt2" link -I "$jar" --manifest "$d/AndroidManifest.xml" --version-code "$4" --version-name "$5" \
    --min-sdk-version "$6" --target-sdk-version 36 -o "$d/u.apk" "$d/res.zip"
  (cd "$work" && zip -q "$d/u.apk" classes.dex)
  "$bt/zipalign" -f 4 "$d/u.apk" "$d/a.apk"
  "$bt/apksigner" sign --ks "$work/k.jks" --ks-pass pass:testpass --out "$here/$1.apk" "$d/a.apk"
  rm -f "$here/$1.apk.idsig"
}
build classic-1 res-classic dev.shipbeta.sample 1 1.0.0 24 &
build classic-2 res-classic dev.shipbeta.sample 2 1.1.0 24 &
build adaptive res-adaptive dev.shipbeta.adaptive 7 2.0-beta 26 &
wait
