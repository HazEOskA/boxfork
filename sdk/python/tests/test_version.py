"""One release has one version: the Python package, ``boxfork.__version__``,
the images that the Helm chart runs by default, the OpenAPI file of the
HTTP API and the plugin for Claude Code all carry it."""

import json
import os
import re
import shutil
import subprocess
import tempfile
import unittest

SDK = os.path.join(os.path.dirname(__file__), "..")
ROOT = os.path.join(SDK, "..", "..")
PLUGIN = ["skills", "boxfork", ".claude-plugin", "plugin.json"]


def found(path, pattern, root=SDK):
    with open(os.path.join(root, *path), encoding="utf-8") as f:
        got = re.findall(pattern, f.read(), re.MULTILINE)
    if len(got) != 1:
        raise AssertionError("%s: %d lines match %s" % ("/".join(path), len(got), pattern))
    return got[0]


def plugin_version(root=ROOT):
    with open(os.path.join(root, *PLUGIN), encoding="utf-8") as f:
        return json.load(f)["version"]


class OneVersion(unittest.TestCase):
    def test_the_package_the_module_and_the_chart_have_one_version(self):
        package = found(["pyproject.toml"], r'^version = "(.*)"$')
        module = found(["src", "boxfork", "__init__.py"], r'^__version__ = "(.*)"$')
        chart = found(["..", "..", "operator", "chart", "Chart.yaml"], r'^appVersion: "?([^"\n]*)"?$')
        self.assertRegex(package, r"^(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)$")
        self.assertEqual(module, package, "boxfork.__version__; run scripts/set_version.sh")
        self.assertEqual(chart, package, "operator/chart/Chart.yaml appVersion; run scripts/set_version.sh")
        with open(os.path.join(SDK, "..", "..", "docs", "reference", "openapi.json"), encoding="utf-8") as f:
            api = json.load(f)["info"]["version"]
        self.assertEqual(api, package, "docs/reference/openapi.json info.version; run scripts/set_version.sh")
        self.assertEqual(plugin_version(), package, "%s version; run scripts/set_version.sh" % "/".join(PLUGIN))

    def test_set_version_writes_the_version_of_the_plugin(self):
        """scripts/set_version.sh, run on a copy of the files it edits, gives
        the plugin the new version, as it gives the package."""
        script = os.path.join(ROOT, "scripts", "set_version.sh")
        with open(script, encoding="utf-8") as f:
            edited = re.findall(r"^edit (\S+) ", f.read(), re.MULTILINE)
        self.assertIn("/".join(PLUGIN), edited, "scripts/set_version.sh does not edit the plugin")
        with tempfile.TemporaryDirectory() as copy:
            for path in edited + ["scripts/set_version.sh"]:
                os.makedirs(os.path.join(copy, os.path.dirname(path)), exist_ok=True)
                shutil.copy(os.path.join(ROOT, path), os.path.join(copy, path))
            subprocess.run(["sh", os.path.join(copy, "scripts", "set_version.sh"), "9.8.7"],
                           check=True, capture_output=True)
            self.assertEqual(found(["sdk", "python", "pyproject.toml"], r'^version = "(.*)"$', copy), "9.8.7")
            self.assertEqual(plugin_version(copy), "9.8.7")


if __name__ == "__main__":
    unittest.main()
