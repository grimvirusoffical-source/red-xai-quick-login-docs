"""All package manifests carry the same release version."""
import json, os, re, unittest
R = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
rd = lambda p: open(os.path.join(R, p), encoding="utf-8").read()
class Version(unittest.TestCase):
    def test_versions_match(self):
        v = re.search(r'^version = "([^"]+)"', rd("pyproject.toml"), re.M).group(1)
        found = {
            "redsecretsxai": re.search(r'__version__ = "([^"]+)"', rd("redsecretsxai/__init__.py")).group(1),
            "redxai": re.search(r'__version__ = "([^"]+)"', rd("redxai/__init__.py")).group(1),
            "npm": json.loads(rd("packages/npm/package.json"))["version"],
            "nuget": re.search(r"<Version>([^<]+)</Version>", rd("packages/nuget/RedXAI.Encrypt/RedXAI.Encrypt.csproj")).group(1),
            "maven": re.search(r"<artifactId>red-xai-encrypt</artifactId>\s*<version>([^<]+)</version>", rd("packages/maven/pom.xml")).group(1),
            "cmake": re.search(r"project\(red-xai-encrypt VERSION ([\d.]+)", rd("packages/cpp/CMakeLists.txt")).group(1),
            "vcpkg": json.loads(rd("ports/red-xai-encrypt/vcpkg.json"))["version"],
        }
        for k, got in found.items():
            self.assertEqual(got, v, k)
        self.assertIn("## [%s]" % v, rd("CHANGELOG.md"))
