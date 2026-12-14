"""Fail closed on accidental private files, private text, or missing public docs."""
from pathlib import Path
import json
import re
import subprocess
import sys
from html.parser import HTMLParser
from urllib.parse import urlsplit

root=Path(__file__).resolve().parent.parent
command=['git','ls-files','--cached','--others','--exclude-standard']
files=subprocess.run(command,cwd=root,check=True,capture_output=True,text=True).stdout.splitlines()
forbidden_ext={'.keystore','.jks','.dpapi','.pfx','.p12'}
text_ext={'.md','.go','.java','.cs','.xaml','.xml','.yml','.yaml','.ps1','.py','.json','.toml','.txt','.mod','.sum','.html','.iss','.pem'}
failures=[]
for name in files:
    path=root/name
    parts=Path(name).parts
    if any(part in {'.local','build','results','bin','obj','.git','.orchestration','audit'} for part in parts) or parts[:2]==('docs','duet-dev') or path.suffix.lower() in forbidden_ext or path.name.endswith('.private.json'):
        failures.append('Private/generated file selected: '+name);continue
    if path.name in {'progress.md','desktop-plan.md'}:failures.append('Private work notes selected: '+name)
    if path.suffix.lower() not in text_ext or not path.is_file():continue
    text=path.read_text(encoding='utf-8-sig')
    if re.search(r'-----BEGIN (?:RSA |EC |OPENSSH |ENCRYPTED )?PRIVATE KEY-----',text):failures.append('Private-key block: '+name)
    if not name.startswith('third_party/'):
        if re.search(r'\b[A-Z]:[/\\]Users[/\\](?!Public\b|Default\b)[^/\\\s]+',text,re.I):failures.append('Personal Windows home path: '+name)
        if re.search(r'[A-Z0-9._%+-]+@(?:gmail|hotmail|outlook|icloud)\.com',text,re.I):failures.append('Personal email: '+name)
        if any(character in text for character in '\u011f\u011e\u0131\u0130\u015f\u015e'):failures.append('Non-English Turkish text: '+name)
    if name.startswith(('docs/','site/')) or name=='README.md':
        if re.search(r'(?i)\b(?:test[ _-]?id|device[ _-]?serial|phone[ _-]?serial)\s*[:=]?\s*[A-Za-z0-9]{8,}',text):failures.append('Session/device identifier in public documentation: '+name)
        if re.search(r'\bSM-S[0-9]{3}[A-Z]?\b',text):failures.append('Device-specific model in public documentation: '+name)
        if re.search(r'(?:\.\./)?(?:results/|\.local/)',text):failures.append('Private evidence link in public documentation: '+name)
    if path.suffix=='.md':
        for link in re.findall(r'!?\[[^\]]*\]\(([^)]+)\)',text):
            if re.match(r'^[a-z]+:',link) or link.startswith('#'):continue
            target=(path.parent/link.split('#',1)[0]).resolve()
            if not target.is_relative_to(root) or not target.exists():failures.append('Broken local link in '+name+': '+link)
required=['docs/reverse-tethering-engineering.md','site/engineering.html','LICENSE','README.md','CONTRIBUTING.md','SECURITY.md','PRIVACY.md','docs/INSTALLATION.md','docs/START-HERE.html','packaging/platform-tools.json','packaging/android-signing-certificate.pem']
for name in required:
    if not (root/name).is_file():failures.append('Missing public file: '+name)
if 'GNU GENERAL PUBLIC LICENSE' not in (root/'LICENSE').read_text(encoding='utf-8'):failures.append('Missing GPL license text')
metadata=json.loads((root/'packaging/platform-tools.json').read_text(encoding='utf-8'))
if not re.fullmatch('[a-f0-9]{64}',metadata['sha256']) or not metadata['url'].startswith('https://dl.google.com/android/repository/'):failures.append('Unpinned/unexpected SDK download')
managed=(root/'internal/adb/managed_tools.go').read_text(encoding='utf-8')
if '"'+metadata['version']+'"' not in managed:failures.append('Managed SDK version differs between UI and daemon')
action_lock=json.loads((root/'.github/actions-lock.json').read_text(encoding='utf-8'))
for workflow in (root/'.github/workflows').iterdir():
    if workflow.suffix not in {'.yml','.yaml'}:continue
    for action,version in re.findall(r'^\s*(?:-\s*)?uses:\s*([^\s#]+)[ \t]*(?:#[ \t]*(\S+))?',workflow.read_text(encoding='utf-8'),re.M):
        pin=re.fullmatch(r'([^@]+)@([a-f0-9]{40})',action)
        if not pin:
            failures.append('Unpinned action in '+workflow.name+': '+action)
        elif action_lock.get(pin[1]) != {'sha':pin[2],'version':version}:
            failures.append('Action pin differs from lockfile in '+workflow.name+': '+action)
class PublicHTMLParser(HTMLParser):
    def __init__(self):
        super().__init__()
        self.ids = set()
        self.references = []

    def handle_starttag(self, tag, attrs):
        attrs = dict(attrs)
        if "id" in attrs:
            self.ids.add(attrs["id"])
        if tag == "a" or (tag == "link" and attrs.get("rel") == "icon"):
            self.references.append(attrs.get("href", ""))
        if tag == "img":
            self.references.append(attrs.get("src", ""))


pages = {}
for name in ("docs/START-HERE.html", "site/index.html", "site/engineering.html"):
    path = root / name
    if not path.is_file():
        failures.append("Missing public HTML: " + name)
        continue
    page = PublicHTMLParser()
    page.feed(path.read_text(encoding="utf-8"))
    pages[path] = page

# Pages copies these two assets into the published site.
site_assets = {
    root / "site/desktop-preview.png": root / "docs/images/desktop-preview.png",
    root / "site/usb-relay.ico": root / "desktop/UsbRelay/Assets/usb-relay.ico",
}
for path, page in pages.items():
    for reference in page.references:
        link = urlsplit(reference)
        if link.scheme or link.netloc:
            continue
        target = (path.parent / link.path).resolve() if link.path else path
        if target.is_dir():
            target /= "index.html"
        asset = site_assets.get(target, target)
        if not reference or not target.is_relative_to(root) or not asset.is_file():
            failures.append(f"Broken local HTML reference in {path.relative_to(root)}: {reference}")
        elif link.fragment and target in pages and link.fragment not in pages[target].ids:
            failures.append(f"Broken HTML anchor in {path.relative_to(root)}: {reference}")

offline = pages.get(root / "docs/START-HERE.html")
if offline and "https://github.com/enesoglu/android-usb-reverse-tethering/releases" not in offline.references:
    failures.append("Offline guide download link is missing")

for renderer in ("render-guide.py", "render-engineering.py"):
    check = subprocess.run([sys.executable, str(root / "scripts" / renderer), "--check"], cwd=root)
    if check.returncode:
        failures.append("HTML render mismatch: " + renderer)

public_docs = (root / "packaging/public-docs.txt").read_text(encoding="utf-8").splitlines()
tracked = set(subprocess.check_output(["git", "ls-files"], cwd=root, text=True).splitlines())
for name in public_docs:
    if not name.startswith("docs/") or name not in tracked or not (root / name).is_file():
        failures.append("Invalid packaged documentation: " + name)
for name in ("docs/INSTALLATION.md", "docs/INSTALLATION-CLI.md", "docs/START-HERE.html", "docs/RELEASE-NOTES.md"):
    if name not in public_docs:
        failures.append("Missing packaged documentation: " + name)

version = json.loads((root / "version.json").read_text(encoding="utf-8"))["version"]
notes = (root / "docs/RELEASE-NOTES.md").read_text(encoding="utf-8").splitlines()
changelog = (root / "CHANGELOG.md").read_text(encoding="utf-8").splitlines()
if not notes or notes[0] != f"# USB Relay {version}":
    failures.append("Release notes heading does not match version.json")
if f"## {version}" not in changelog:
    failures.append("CHANGELOG has no entry for the version in version.json")
if failures:
    for failure in failures:print('FAIL: '+failure)
    raise SystemExit(1)
print("PASS: published HTML and links, packaged docs, release version, action pins and private-file exclusion")
