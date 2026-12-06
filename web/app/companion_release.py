"""Public Companion release information and collector compatibility gate."""
from pathlib import Path
import re
from fastapi.responses import JSONResponse

VERSION = '022'
MINIMUM_VERSION = '022'
FILENAME = f'EVEOSINT-Companion-{VERSION}.exe'
BINARY = Path(__file__).resolve().parents[1] / 'static' / 'companion' / FILENAME
DOWNLOAD_PAGE = 'https://www.eveosint.com/public/downloads'
HEADER = 'X-EVEOSINT-Companion-Version'
# Updated alongside the built, versioned download asset.
SHA256 = '6d752fda8e40007624961883d5ee21d9efbafcece39a0ca04ad93911f153de9c'


def require_version(request):
    value = request.headers.get(HEADER, '')
    if not re.fullmatch(r'[0-9]{3}', value) or not int(MINIMUM_VERSION) <= int(value) <= int(VERSION):
        return JSONResponse(dict(status='upgrade_required', companion_version=VERSION,
            minimum_companion_version=MINIMUM_VERSION, download_url=DOWNLOAD_PAGE,
            message='Update EVEOSINT Companion before sending data.'), status_code=426,
            headers={'Cache-Control': 'no-store'})
    return None


def metadata():
    return dict(companion_version=VERSION, minimum_companion_version=MINIMUM_VERSION,
                download_url=DOWNLOAD_PAGE)
