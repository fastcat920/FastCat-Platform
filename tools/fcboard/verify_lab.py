"""Read-only validation of the delivered lab files and input provenance."""
import hashlib
import json
import sys
from pathlib import Path


def checksum(p):
    with p.open('rb') as f:
        h = hashlib.sha256()
        for chunk in iter(lambda: f.read(1 << 20), b''):
            h.update(chunk)
        return h.hexdigest()


def main():
    root = Path(__file__).resolve().parents[3]
    manifest = root / 'evidence' / 'files.json'
    if manifest.resolve() != manifest or not manifest.is_file():
        sys.exit('The standalone laboratory manifest is missing.')
    data = json.loads(manifest.read_text())
    if (data.get('format') != 1 or data.get('production_authorized') is not False
            or 'fcboard-lab.patch' not in data.get('files', {}) or 'LAB.md' not in data['files']):
        sys.exit('Not an isolated lab manifest.')
    invalid = 0
    for name, expected in data['files'].items():
        path = root / name
        if (not name or Path(name).is_absolute() or '..' in Path(name).parts
                or path.resolve() != path or not path.is_file() or checksum(path) != expected):
            invalid += 1
    if invalid:
        sys.exit('Unverified file count: '+str(invalid))
    print('Verified', len(data['files']), 'listed files. This is an integrity check only.')
    print('Manifest SHA-256', checksum(manifest))


if __name__ == '__main__':
    main()
