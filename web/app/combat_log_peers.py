"""Recover support peers from custom EVE log labels without changing raw payloads."""
import html
import re

SUPPORT = {'shield boosted': 'shield', 'armor repaired': 'armor',
           'hull repaired': 'hull', 'capacitor transmitted': 'capacitor'}
DIRECTION = re.compile(r'remote (shield boosted|armor repaired|hull repaired|capacitor transmitted) (by|to) ')
LABEL = re.compile(r'<u>\s*<b>(.*?)</b>\s*</u>.*?<b>(.*?)</b>(.*)', re.S)
TAGS = re.compile(r'\[([^\[\]/\s]+)/([^\[\]/\s]+)\]')
HTML = re.compile(r'<[^>]*>')


def clean(value):
    return html.unescape(HTML.sub('', value)).strip()[:256]


def normalized_peers(event):
    raw = event.get('raw', '').split('\n', 1)[0]
    direction = DIRECTION.search(raw)
    if not direction:
        return {}
    kind = SUPPORT[direction[1]] + ('_in' if direction[2] == 'by' else '_out')
    if kind != event.get('kind'):
        return {}
    label = LABEL.search(raw[direction.end():])
    if not label:
        return {}
    tags = TAGS.search(clean(label[3]))
    ship, name = clean(label[1]), clean(label[2])
    if not tags or not ship or not name:
        return {}
    field = 'source' if direction[2] == 'by' else 'target'
    peer = dict(event.get(field) or {}, name=name, ship=ship,
                alliance=tags[1], corporation=tags[2])
    return {field: peer} if peer != event.get(field) else {}


def is_tag_actor(actor):
    # The old parser mistook [ALLIANCE/CORPORATION] for a character name.
    return bool(not actor.get('character_id') and not actor.get('corporation')
                and not actor.get('alliance') and TAGS.fullmatch('['+actor.get('name', '')+']'))
