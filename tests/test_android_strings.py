"""Check Android string resource names and printf placeholders offline."""

import re
import unittest
import xml.etree.ElementTree as ET
from collections import Counter
from pathlib import Path


RES = Path(__file__).resolve().parents[1] / "android" / "res"
# Match numbered arguments and simple unnumbered Java format conversions.
# Consume literal %% first, so %%1$s is not an argument.
PLACEHOLDER = re.compile(r"%%|%(?:[1-9]\d*\$)?(?:[tT][a-zA-Z]|[bBhHsScCdoxXeEfgGaA])")


def placeholder_signature(text):
    positional = Counter()
    sequential = []
    for match in PLACEHOLDER.finditer(text):
        token = match.group()
        if token == "%%":
            continue
        if "$" in token:
            positional[token] += 1
        else:
            sequential.append(token)
    return positional, sequential


def read_strings(path):
    strings = {}
    for element in ET.parse(path).getroot().findall("string"):
        name = element.get("name")
        if not name or name in strings:
            raise AssertionError(f"{path}: missing or duplicate string name: {name!r}")
        strings[name] = element
    return strings


def translation_issues(source, translated, filename):
    excluded = {
        name for name, element in source.items()
        if element.get("translatable") == "false"
    }
    expected = source.keys() - excluded
    actual = translated.keys() - excluded
    issues = []
    for name in sorted(expected - actual):
        issues.append(f"{filename}: {name}: missing translation")
    for name in sorted(actual - expected):
        issues.append(f"{filename}: {name}: extra string")
    for name in sorted(expected & actual):
        if source[name].get("formatted") == "false":
            continue
        original = placeholder_signature("".join(source[name].itertext()))
        localized = placeholder_signature("".join(translated[name].itertext()))
        if original != localized:
            issues.append(
                f"{filename}: {name}: placeholders {localized!r}, expected {original!r}"
            )
    return issues


class AndroidStringsTests(unittest.TestCase):
    def test_translations_match_source(self):
        source = read_strings(RES / "values" / "strings.xml")
        paths = sorted(RES.glob("values-*/strings.xml"))
        self.assertTrue(paths, "No translated strings.xml files found")
        for path in paths:
            filename = path.relative_to(RES)
            with self.subTest(filename=filename):
                issues = translation_issues(source, read_strings(path), filename)
                self.assertFalse(issues, "\n".join(issues))

    def test_placeholder_signature(self):
        self.assertEqual(
            placeholder_signature("%%1$s %2$d %1$s %1$s"),
            placeholder_signature("%1$s %2$d %1$s %%"),
        )
        self.assertNotEqual(
            placeholder_signature("%1$s %1$s"), placeholder_signature("%1$s")
        )
        self.assertNotEqual(
            placeholder_signature("%1$s"), placeholder_signature("%1$d")
        )
        self.assertNotEqual(
            placeholder_signature("%s %d"), placeholder_signature("%d %s")
        )
        self.assertEqual(placeholder_signature("%%"), (Counter(), []))

    def test_translation_reports_file_and_string(self):
        def strings(xml):
            return {e.attrib["name"]: e for e in ET.fromstring(xml)}

        source = strings(
            '<resources><string name="title">%1$s</string>'
            '<string name="subtitle">Hello</string>'
            '<string name="constant" translatable="false">Fixed</string>'
            '<string name="plain" formatted="false">100%off</string></resources>'
        )
        translated = strings(
            '<resources><string name="title">%1$d</string>'
            '<string name="other">Extra</string>'
            '<string name="plain">100% off</string></resources>'
        )
        issues = translation_issues(source, translated, "values-example/strings.xml")
        self.assertEqual(len(issues), 3)
        for issue, name, reason in zip(
            issues,
            ("subtitle", "other", "title"),
            ("missing translation", "extra string", "placeholders"),
        ):
            self.assertIn(f"values-example/strings.xml: {name}: {reason}", issue)

        translated = strings(
            '<resources><string name="title">%1$s</string>'
            '<string name="subtitle">Hi</string>'
            '<string name="plain">100% off</string></resources>'
        )
        self.assertEqual(translation_issues(source, translated, "sample.xml"), [])


if __name__ == "__main__":
    unittest.main()
