#!/usr/bin/env python3
"""Build the Windows Companion and its single-file architecture-selecting launcher.

Toolchains must already be installed; this script never downloads a toolchain.
"""
import argparse
import gzip
import hashlib
import os
import re
from pathlib import Path
import shutil
import subprocess

ROOT = Path(__file__).resolve().parent
VERSION = re.search(r'const companionVersion = "([0-9]{3})"', (ROOT / 'version.go').read_text()).group(1)


def executable(value):
    found = shutil.which(value)
    path = Path(found or value).expanduser().resolve()
    if not path.is_file():
        raise SystemExit('Go toolchain not found: ' + value)
    return str(path)


def run(go, args, folder, arch=None):
    env = os.environ.copy()
    if arch:
        env.update(CGO_ENABLED='0', GOOS='windows', GOARCH=arch)
    else:
        # Tests run on the build host, even if its shell has cross-build settings.
        for key in ('GOOS', 'GOARCH', 'CGO_ENABLED'):
            env.pop(key, None)
    subprocess.run([go, *args], cwd=folder, env=env, check=True)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--go', default='go', help='Recent Go toolchain for Windows 10+ builds')
    parser.add_argument('--legacy-go', required=True, help='Separate Go 1.20.x binary for Windows 7/8 builds')
    args = parser.parse_args()
    modern, legacy = executable(args.go), executable(args.legacy_go)
    result = subprocess.run([legacy, 'version'], capture_output=True, text=True, check=True)
    if ' go1.20' not in result.stdout:
        parser.error('--legacy-go must point to a Go 1.20.x toolchain')
    run(modern, ['test', './...'], ROOT)
    output = ROOT / 'dist'
    payloads = ROOT / 'launcher' / 'payloads'
    output.mkdir(exist_ok=True)
    payloads.mkdir(exist_ok=True)
    for variant, arch, go in [('386', '386', modern), ('amd64', 'amd64', modern),
                              ('arm64', 'arm64', modern), ('legacy-386', '386', legacy),
                              ('legacy-amd64', 'amd64', legacy)]:
        target = output / ('reader-' + variant + '.exe')
        run(go, ['build', '-trimpath', '-buildvcs=false', '-ldflags', '-s -w -H=windowsgui',
                 '-o', str(target), '.'], ROOT, arch)
        (payloads / (variant + '.gz')).write_bytes(gzip.compress(target.read_bytes(), compresslevel=9, mtime=0))
    run(legacy, ['test', './...'], ROOT / 'launcher')
    target = output / ('EVEOSINT-Companion-' + VERSION + '.exe')
    run(legacy, ['build', '-trimpath', '-buildvcs=false', '-ldflags', '-s -w -H=windowsgui',
                 '-o', str(target), '.'], ROOT / 'launcher', '386')
    checksum = hashlib.sha256(target.read_bytes()).hexdigest()
    (output / (target.name + '.sha256')).write_text(checksum + '  ' + target.name + '\n')
    print(target)
    print('SHA256: ' + checksum)


if __name__ == '__main__':
    main()
