"""Closed mobile workflow fixtures. Never contact a phone, Apple or GitHub."""
import hashlib
import json
import os
from pathlib import Path
import re
import subprocess
import tempfile
import textwrap
import unittest

ROOT = Path(__file__).resolve().parents[2]


class MobileNativeTests(unittest.TestCase):
    def setUp(self):
        temporary = tempfile.TemporaryDirectory(prefix="code mobile fixture ")
        self.addCleanup(temporary.cleanup)
        self.root = Path(temporary.name).resolve()
        self.tools = self.root / "tools"
        self.tools.mkdir()
        self.build = self.root / "apps/mobile/build"
        self.build.mkdir(parents=True)
        self.env = {
            "PATH": str(self.tools) + os.pathsep + os.environ["PATH"],
            "HOME": str(self.root), "RUNNER_TEMP": str(self.root), "SIGNING": str(self.root),
            "RELEASE_VERSION": "9.8.7", "RELEASE_BUILD": "42",
        }

    def tool(self, name, script):
        path = self.tools / name
        path.write_text("#!/bin/bash\nset -eu\n" + script)
        path.chmod(0o755)

    def step(self, name, workflow="mobile", **env):
        body = (ROOT / f".github/workflows/{workflow}.yml").read_text()
        step = re.split(r"\n(?=      - |  [^ ])", body.split(f"      - name: {name}\n", 1)[1], maxsplit=1)[0]
        script = textwrap.dedent(step.split("        run: |\n", 1)[1])
        script = script.replace("/usr/libexec/PlistBuddy", "fixture-plist")
        return subprocess.run(["bash", "-c", script], cwd=self.root, env={**self.env, **env},
                              capture_output=True, text=True)

    def test_native_build_settings(self):
        action = (ROOT / ".github/actions/mobile/action.yml").read_text()
        self.assertLess(action.index("uses: ./.github/actions/harness"), action.index("bash apps/mobile/tool/prepare.sh"))
        workflow = (ROOT / ".github/workflows/mobile.yml").read_text()
        for line in ["java-version: '21'", "cache-dependency-path: go.sum",
                     "platforms;android-36 build-tools;36.0.0 ndk;28.2.13676358",
                     "ANDROID_NDK_HOME=%s/ndk/28.2.13676358", "IOS_PROFILE_UUID=%s",
                     "bash apps/mobile/tool/test.sh", "bash apps/mobile/tool/build.sh ios --distribution"]:
            self.assertIn(line, workflow)
        for role in ["android", "ios"]:
            self.assertIn(f"if: always() && needs.policy.outputs.{role}_upload == 'true'", workflow)

    def test_ios_permissions_use_the_shared_catalogs(self):
        folder = ROOT / "internal/mobile/i18n/locales"
        expected = {"NSCameraUsageDescription", "NSPhotoLibraryUsageDescription", "NSLocalNetworkUsageDescription"}
        catalogs = {}
        for path in folder.glob("*.json"):
            catalogs[path.stem] = {k: v for k, v in json.loads(path.read_text()).items()
                                   if re.fullmatch("NS[A-Za-z]+UsageDescription", k)}
        self.assertIn("en", catalogs)
        self.assertIn("zh-CN", catalogs)
        for tag, messages in catalogs.items():
            with self.subTest(language=tag):
                self.assertEqual(set(messages), expected)
                for key, value in messages.items():
                    self.assertIsInstance(value, str)
                    self.assertTrue(value.strip())
                    if tag == "en":
                        self.assertTrue(value.isascii())
                    else:
                        self.assertNotEqual(value, catalogs["en"][key])

    def test_android_distribution_signer_package_and_arch(self):
        self.tool("apksigner", 'echo "Signer #1 certificate SHA-256 digest: abcdef"')
        self.tool("aapt2", """echo "package: name='com.sailry.sailry_mobile' versionCode='42' versionName='9.8.7'"
echo "native-code: '${ARCH:-arm64-v8a}'"
""")
        sdk = self.root / "sdk" / "build-tools"
        sdk.mkdir(parents=True)
        (sdk / "36.0.0").symlink_to(self.tools, target_is_directory=True)
        self.env.update(ANDROID_HOME=str(sdk.parent), ANDROID_SIGNING_SHA256="AB:CD:EF")
        package = self.build / "Sailry-android-arm64.apk"
        package.write_bytes(b"fixture")
        for changes in ({"ANDROID_SIGNING_SHA256": "11:22"}, {"RELEASE_BUILD": "41"}, {"ARCH": "x86_64"}, {}):
            with self.subTest(changes=changes):
                result = self.step("Verify and stage Android distribution APK", **changes)
                self.assertEqual(result.returncode == 0, not changes, result.stderr)
                self.assertEqual((self.root / package.name).exists(), not changes)

    def test_ios_distribution_signature_profile_and_version(self):
        self.tool("ditto", 'mkdir -p "$4/Payload/Sailry Code.app"')
        self.tool("codesign", 'test "$1" = --verify && test "${VALID:-yes}" = yes')
        self.tool("security", 'test "$1" = cms')
        self.tool("fixture-plist", '''case "$2" in
  "Print :UUID") echo fixture ;;
  "Print :CFBundleIdentifier") echo com.sailry.sailryMobile ;;
  "Print :CFBundleShortVersionString") echo 9.8.7 ;;
  "Print :CFBundleVersion") echo 42 ;;
  *) exit 1 ;;
esac''')
        self.env.update(IOS_PROFILE_UUID="fixture", RELEASE_VERSION="9.8.7-rc.1")
        package = self.build / "Sailry-ios.ipa"
        package.write_bytes(b"fixture")
        for changes in ({"VALID": "no"}, {"RELEASE_BUILD": "41"}, {"IOS_PROFILE_UUID": "wrong"}, {}):
            with self.subTest(changes=changes):
                result = self.step("Verify and stage App Store Connect IPA", **changes)
                self.assertEqual(result.returncode == 0, not changes, result.stderr)
                self.assertEqual((self.root / package.name).exists(), not changes)

    def test_simulator_preview_requires_launch(self):
        build = self.root / "apps/mobile/tool/build.sh"
        build.parent.mkdir()
        build.write_text('test "$*" = ios-simulator\n')
        self.tool("fixture-plist", 'echo dev.sailry.code.preview')
        self.tool("sleep", "exit 0")
        self.tool("xcrun", """case "$*" in
  "simctl list devices available -j") echo '{"devices":{"iOS-26":[{"name":"iPhone","isAvailable":true,"udid":"fixture"}]}}' ;;
  "simctl install fixture apps/mobile/build/ios-simulator/Sailry Code.app") touch installed ;;
  "simctl bootstatus fixture -b") exit 0 ;;
  "simctl shutdown fixture") touch stopped ;;
  "simctl launch fixture dev.sailry.code.preview") test -f installed; echo "preview: $FIXTURE_PID"; exit "$STATUS" ;;
  *) exit 1 ;;
esac""")
        for status in ("0", "37"):
            result = self.step("Build and launch the simulator preview", STATUS=status, FIXTURE_PID=str(os.getpid()))
            self.assertEqual(result.returncode, int(status), result.stderr)
            (self.root / "installed").unlink()
            (self.root / "stopped").unlink()

    def test_release_labels_match_the_verified_mobile_build(self):
        self.tool("gh", '''case "$1 $2" in
  "release view") echo '{"databaseId":1,"isDraft":true}' ;;
  "api --paginate") printf '%s' "$EXISTING" ;;
  "release upload") shift 3; printf '%s\\n' "$@" > uploads ;;
  "release edit") touch published ;;
  *) exit 1 ;;
esac''')
        self.env.update(GH_REPO="fixture/code", GITHUB_REF_NAME="v9.8.7", VERSION="9.8.7", MOBILE_BUILD="42")
        # Keep the upload directory separate from the fake tools and result files.
        self.root = self.root / "assets"
        self.root.mkdir()
        packages = {"Sailry-android-arm64.apk": "Android build 42", "Sailry-ios.ipa": "iOS build 42"}
        for name in packages:
            (self.root / name).write_bytes(b"fixture")
        digest = hashlib.sha256(b"fixture").hexdigest()
        step = "Gather a draft without replacing historical assets"
        for name in packages:
            result = self.step(step, "release", EXISTING=f"{name}\tuploaded\tsha256:{digest}\twrong\n")
            self.assertNotEqual(result.returncode, 0)
            self.assertFalse((self.root / "published").exists())
        result = self.step(step, "release", EXISTING="")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertCountEqual((self.root / "uploads").read_text().splitlines(),
                              [f"{name}#{label}" for name, label in packages.items()])
        self.assertTrue((self.root / "published").exists())


if __name__ == "__main__":
    unittest.main()
