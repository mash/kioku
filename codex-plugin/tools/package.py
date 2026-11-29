#!/usr/bin/env python3
"""Build a self-contained Codex marketplace and npm tarball; never publish."""
import argparse
import hashlib
import json
from pathlib import Path
import re
import shutil
import subprocess
import tarfile
import tempfile

ROOT = Path(__file__).resolve().parents[2]
TARGETS = ('darwin-amd64', 'darwin-arm64', 'linux-amd64', 'linux-arm64')
BUILDINFO = 'github.com/mash/kioku/internal/buildinfo'


def write_json(path, value):
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(json.dumps(value, ensure_ascii=False, indent=2) + '\n')


def unique_marker(text, marker):
    if text.count(marker) != 1:
        raise ValueError(f'canonical skill changed; review Codex adaptation: {marker[:80]!r}')
    return text.index(marker)


def replace_line(text, prefix, replacement):
    start = unique_marker(text, prefix)
    if start and text[start - 1] != '\n':
        raise ValueError(f'expected a line starting with {prefix!r}')
    end = text.find('\n', start)
    return text[:start] + replacement + (text[end:] if end != -1 else '')


def replace_section(text, first, last, replacement):
    start, end = unique_marker(text, first), unique_marker(text, last)
    if start >= end:
        raise ValueError(f'canonical skill sections out of order: {first!r}, {last!r}')
    return text[:start] + replacement + text[end:]


def adapt_skill(text):
    text = replace_section(text, 'In the plugin, write the following path as the CLI command name',
                           '- **local mode**', '''In the Codex plugin, use the absolute path of the bundled CLI shown by the SessionStart hook.
If there was no hook notice, resolve `../../bin/kioku` from the actual location of this SKILL.md.
Replace `kioku` in this skill and its references with that absolute path, using proper shell quoting.
Do not use variables or command substitution as the command name. Start with the absolute CLI path and specify the target with `-C`.
Run `version` once at startup. If the package is corrupt, missing, or has a checksum mismatch, explain how to reinstall it and stop.
Do not work around a broken package with a different CLI from PATH or with MCP.
If the hook is untrusted, explain how to review it in Codex's hook trust screen. Do not edit trust settings automatically.
The plugin bundles the CLI. No global installation, download, or PATH setup is required.
Keep any established selection and retrieval state across resumption and compaction. Do not pull again just because of a startup notice.

''')
    text = replace_line(text, '  In chat and Cowork, point to the plugin’s Connectors tab',
                        '  Explain how to configure a connection in Codex. This bundled plugin does not include an MCP connection.')
    return replace_line(text, 'For example, Claude Code uses',
                        'Look for Kioku wiki_read among the connected tools. Do not guess a tool name.')


def adapt_selection(text):
    text = replace_line(text, '3. If there is no valid credential and `CLAUDE_CODE_REMOTE_SESSION_ID`',
                        '3. If there is no valid credential and the user chose connector login, follow [connector.md](connector.md).')
    text = replace_line(text, '4. If there is no valid credential and this is a local terminal',
                        '4. If there is no valid credential, ask the human to log in from a terminal and wait. '
                        'Quote the actual absolute bundled CLI path, P, and SERVER as needed, and show the equivalent of '
                        '`/absolute/plugin/bin/kioku -C /absolute/project --server https://kioku.magicians.ee login`. '
                        'The human completes browser authentication. Do not read credential files or ask them to copy them. '
                        'If they cannot use a terminal, explain the options in [connector.md](connector.md). '
                        'After human login, follow “Retrieve all projects after human login.”')
    text = replace_line(text, '- If the CLI is missing from the CLI path',
                        '- If the bundled CLI is missing or corrupt, explain how to reinstall it and stop. '
                        'Do not work around it with PATH or MCP.')
    return replace_section(text, '## Without the plugin (Codex and similar clients)', '## Scope of shared records', '')


def check_binary(path, target, version, commit):
    if not path.is_file() or path.is_symlink():
        raise ValueError(f'missing or symlinked binary: {path}')
    metadata = subprocess.check_output(['go', 'version', '-m', str(path)], text=True)
    os_name, arch = target.split('-')
    for setting in (f'GOOS={os_name}', f'GOARCH={arch}'):
        if not re.search(r'\b' + re.escape(setting) + r'(?:\s|$)', metadata):
            raise ValueError(f'{target}: wrong build target ({setting})')
    receipt = json.loads(path.with_name('build.json').read_text())
    expected = {'version': version, 'commit': commit, 'target': target,
                'sha256': hashlib.sha256(path.read_bytes()).hexdigest()}
    if receipt != expected:
        raise ValueError(f'{target}: build receipt does not match binary/package')
    return expected['sha256']


def archive(source, output, prefix):
    # Explicit members prevent accidental traversal through directory symlinks.
    with tarfile.open(output, 'w:gz', format=tarfile.PAX_FORMAT) as tar:
        for path in sorted(source.rglob('*')):
            if path.is_symlink():
                raise ValueError(f'package contains symlink: {path}')
            tar.add(path, arcname=str(Path(prefix) / path.relative_to(source)), recursive=False)


def package(binary_root, output, version, commit, npm_name):
    canonical = json.loads((ROOT / 'plugin/.claude-plugin/plugin.json').read_text())
    if not re.fullmatch(r'v\d+\.\d+\.\d+', version) or version != 'v' + canonical['version']:
        raise ValueError('version must match plugin/.claude-plugin/plugin.json')
    if not re.fullmatch(r'[0-9a-f]{40}', commit):
        raise ValueError('commit must be a full lower-case SHA')
    if not re.fullmatch(r'(?:@[a-z0-9][a-z0-9._-]*/)?[a-z0-9][a-z0-9._-]*', npm_name):
        raise ValueError('invalid npm package name')
    if output.exists():
        raise ValueError(f'refusing to overwrite {output}')
    verified = {target: check_binary(binary_root / target.replace('-', '_') / 'kioku',
                                     target, version, commit) for target in TARGETS}
    output.parent.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory(prefix='.codex-package-', dir=output.parent) as tmp:
        stage = Path(tmp) / 'output'
        market = stage / 'marketplace'
        plugin = market / 'plugins/kioku'
        plugin.mkdir(parents=True)
        for name in ('bin', 'hooks', 'prompts'):
            shutil.copytree(ROOT / 'codex-plugin' / name, plugin / name)
        # Only Markdown instruction files belong in the runtime package.
        source = ROOT / 'plugin/skills/kioku'
        for path in source.rglob('*.md'):
            if path.is_symlink():
                raise ValueError(f'skill symlink not allowed: {path}')
            text = path.read_text(encoding='utf-8')
            if path.name == 'SKILL.md':
                text = adapt_skill(text)
            elif path.name == 'selection.md':
                text = adapt_selection(text)
            # Keep named platforms intact so Claude Code-only session and
            # capture instructions do not become instructions for Codex.
            text = re.sub(r'Claude(?! Code| Chat)', 'Codex', text)
            text = text.replace('${CLAUDE_PLUGIN_ROOT}', '/absolute/claude-plugin')
            dest = plugin / 'skills/kioku' / path.relative_to(source)
            dest.parent.mkdir(parents=True, exist_ok=True)
            dest.write_text(text, encoding='utf-8')
        extension = {
            'hooks': './hooks/hooks.json', 'requires_local_executor': True,
            'interface': {'displayName': 'Kioku', 'shortDescription': 'Shared project context with a bundled CLI'},
        }
        manifest = {'$schema': 'https://agent-plugins.org/schemas/1.0.0/plugin.schema.json',
                    'name': 'kioku', 'version': version[1:],
                    'description': 'Kioku shared project wiki with bundled CLI and session context',
                    'extensions': {'com.openai': extension}}
        # Use the documented Codex compatibility format. The tested desktop CLI
        # discovers skills but drops hooks with the portable schema manifest.
        # Do not emit both formats until hook discovery is verified on the target.
        write_json(plugin / '.codex-plugin/plugin.json', {
            'name': manifest['name'], 'version': manifest['version'],
            'description': manifest['description'], 'skills': './skills/', **extension})
        write_json(plugin / 'package.json', {'name': npm_name, 'version': version[1:],
                   'description': manifest['description'], 'license': 'MIT',
                   'files': ['.codex-plugin', 'skills', 'bin', 'libexec', 'hooks',
                             'prompts', 'checksums.json', 'README.md', 'LICENSE']})
        shutil.copyfile(ROOT / 'LICENSE', plugin / 'LICENSE')
        shutil.copyfile(ROOT / 'codex-plugin/README.md', plugin / 'README.md')
        sums = {}
        for target in TARGETS:
            src = binary_root / target.replace('-', '_') / 'kioku'
            dest = plugin / 'libexec' / target / 'kioku'
            dest.parent.mkdir(parents=True)
            shutil.copyfile(src, dest)
            dest.chmod(0o755)
            digest = hashlib.sha256(dest.read_bytes()).hexdigest()
            if digest != verified[target]:
                raise ValueError(f'{target}: binary changed after verification')
            dest.with_name('SHA256SUM').write_text(digest + '\n')
            sums[str(dest.relative_to(plugin))] = digest
        write_json(plugin / 'checksums.json', {'version': version, 'commit': commit, 'sha256': sums})
        write_json(market / '.agents/plugins/marketplace.json', {
            'name': 'kioku', 'interface': {'displayName': 'Kioku'}, 'plugins': [{
                'name': 'kioku', 'source': {'source': 'local', 'path': './plugins/kioku'},
                'policy': {'installation': 'AVAILABLE', 'authentication': 'ON_USE'},
                'category': 'Productivity'}]})
        archive(market, stage / f'kioku-codex_{version}.tar.gz', 'kioku-codex')
        archive(plugin, stage / f'kioku-codex-npm_{version}.tgz', 'package')
        stage.rename(output)


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--binaries', type=Path, required=True)
    parser.add_argument('--output', type=Path, required=True)
    parser.add_argument('--version', required=True)
    parser.add_argument('--commit', required=True)
    parser.add_argument('--npm-name', default='kioku-codex-plugin', help='Unpublished name; ownership must be verified before publishing')
    args = parser.parse_args()
    try:
        package(args.binaries.resolve(), args.output.resolve(), args.version, args.commit, args.npm_name)
    except (ValueError, OSError, subprocess.CalledProcessError) as exc:
        parser.exit(1, f'Packaging failed: {exc}\n')
