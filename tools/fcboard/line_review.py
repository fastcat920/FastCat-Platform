"""Prepare and revalidate an explicit old-group to FCP line mapping offline.

Input is the row projection, before normalization. Drafts and reports deliberately
exclude user IDs, names, endpoints and credentials. Only 'assemble' emits a
sensitive normalized document, for piping directly to fcboard-lab.
"""
import argparse
import collections
import json
import os
import re
import stat
import sys

from normalize import Invalid, MAX_BYTES, normalize, unique
from totals import measure


def require(ok, category):
    if not ok:
        raise Invalid(category)


def parse(stream, limit=MAX_BYTES):
    data = stream.read(limit+1)
    require(len(data) <= limit, 'oversized input')
    return json.loads(data.decode('utf-8'), object_pairs_hook=unique,
                      parse_constant=lambda _: require(False, 'nonfinite number'))


def read_file(path, limit=1 << 20):
    # Never open a pipe or a symlink as an inventory, a review, or a control file.
    fd = os.open(path, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK)
    with os.fdopen(fd, 'rb') as f:
        require(stat.S_ISREG(os.fstat(fd).st_mode), 'expected regular file')
        return parse(f, limit)


def number(v):
    return type(v) is int and 0 < v < 2**63


def name(v):
    return type(v) is str and re.fullmatch(r'[A-Za-z0-9][A-Za-z0-9_-]{0,62}', v)


def inventory(doc):
    require(set(doc) == {'kind', 'lines'} and doc['kind'] == 'synthetic-loopback',
            'only synthetic loopback inventory is accepted')
    items = doc['lines']
    require(type(items) is list and 0 < len(items) <= 10000, 'invalid line inventory')
    lines = {}
    for item in items:
        key, rate = item['line_id'], item['rate_bp']
        require(set(item) == {'line_id', 'rate_bp', 'enabled'} and name(key)
                and key not in lines and number(rate) and 100 <= rate <= 100000
                and type(item['enabled']) is bool, 'invalid or duplicate FCP line')
        lines[key] = item
    return lines


def draft(doc):
    require('handoff' not in doc and name(doc['source']) and number(doc['captured']),
            'draft needs a frozen, unbound source')
    groups = {}
    for g in doc['rights']['groups']:
        gid = g['id']
        require(number(gid) and gid not in groups, 'invalid or duplicate group')
        groups[gid] = dict(group_id=gid, old_nodes=[], lines=[], change_review='')
    require(groups, 'empty permission groups')
    seen = set()
    roots={n['id']:n for n in doc['nodes'] if not n.get('parent')}
    for n in doc['nodes']:
        require(number(n['id']) and n['id'] not in seen, 'invalid or duplicate FCN node')
        seen.add(n['id'])
        root=roots.get(n.get('parent') or n['id'])
        require(root is not None,'missing parent')
        if not n['enabled'] or n.get('hidden') or not root['enabled']:
            continue
        require(len(set(n['groups'])) == len(n['groups']), 'duplicate node group')
        for gid in n['groups']:
            require(number(gid) and gid in groups, 'unknown node group')
            groups[gid]['old_nodes'].append(dict(node_id=n['id'], rate_bp=root['rate_bp']))
    for group in groups.values():
        group['old_nodes'].sort(key=lambda row: row['node_id'])
    return dict(source=doc['source'], captured=doc['captured'],
                groups=[groups[i] for i in sorted(groups)])


def counts(doc):
    by_id = {u['id']: u for u in doc['users']}
    totals = collections.Counter()
    eligible = collections.Counter()
    for m in doc['rights']['members']:
        user = by_id[m['user_id']]
        if not m['plan'] or user['deleted_at']:
            continue
        group = m['group']
        totals[group] += 1
        if (not user['banned'] and (m['expires'] is None or m['expires'] > doc['captured'])
                and m['quota'] > m['upload'] + m['download']):
            require(group, 'an eligible subscriber has no permission group')
            eligible[group] += 1
    return totals, eligible


def panel(doc):
    """Allow only group labels, counts and the non-sensitive mapping draft."""
    result = draft(doc)
    assigned, eligible = counts(doc)
    labels = {g['id']: g['name'] for g in doc['rights']['groups']}
    return dict(draft=result, summary=[dict(group_id=g['group_id'], name=labels[g['group_id']],
                assigned=assigned[g['group_id']], eligible=eligible[g['group_id']])
                for g in result['groups']])


def review(doc, selection, targets):
    base = draft(doc)
    require(set(base) == set(selection) and selection['source'] == base['source']
            and number(selection['captured']) and selection['captured'] == base['captured']
            and type(selection['groups']) is list, 'stale or invalid review')
    old = {g['group_id']: g for g in base['groups']}
    lines = inventory(targets)
    totals, eligible = counts(doc)
    require(set(eligible).issubset(old), 'missing subscriber group')
    report = []
    for g in selection['groups']:
        gid = g['group_id']
        require(number(gid) and gid in old, 'unknown or repeated group')
        src = old.pop(gid)
        require(set(g) == set(src) and type(g['old_nodes']) is list
                and all(number(item['node_id']) and number(item['rate_bp']) for item in g['old_nodes'])
                and sorted(g['old_nodes'], key=lambda n: n['node_id']) == src['old_nodes'],
                'legacy access or multiplier changed')
        require(type(g['lines']) is list and g['lines'], 'missing target lines')
        chosen = set()
        for item in g['lines']:
            key = item['line_id']
            require(set(item) == {'line_id', 'rate_bp'} and name(key) and key not in chosen
                    and number(item['rate_bp']) and key in lines and lines[key]['enabled']
                    and item['rate_bp'] == lines[key]['rate_bp'], 'FCP line unavailable, repeated or repriced')
            chosen.add(key)
        before = sorted(n['rate_bp'] for n in src['old_nodes'])
        after = sorted(n['rate_bp'] for n in g['lines'])
        if before != after or g['change_review'] != '':
            require(name(g['change_review']), 'change review required for multiplier or line count')
        report.append(dict(group_id=gid, assigned=totals[gid], eligible=eligible[gid],
                           previous_rates_bp=before, target_rates_bp=after,
                           line_ids=sorted(chosen), difference=before != after,
                           review_recorded=bool(g['change_review'])))
    require(not old, 'missing group map')
    return dict(production_authorized=False, inventory='synthetic-loopback',
                groups=sorted(report, key=lambda g: g['group_id']))


def assemble(raw, selection, targets, controls):
    doc = normalize(raw)
    review(doc, selection, targets)
    require(type(controls) is dict and all(type(v) is int for v in controls.values())
            and measure(raw) == controls, 'control totals do not match')
    doc['handoff'] = dict(selection, control=controls)
    return doc


def direct(raw, controls):
    doc = normalize(raw)
    require(type(controls) is dict and all(type(v) is int for v in controls.values())
            and measure(raw) == controls, 'control totals do not match')
    doc['handoff'] = dict(source=doc['source'], captured=doc['captured'], direct_groups=True,
                          groups=[], control=controls)
    return doc


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('action', choices=('direct', 'draft', 'panel', 'review', 'assemble'))
    parser.add_argument('--map', dest='mapping')
    parser.add_argument('--lines')
    parser.add_argument('--controls')
    args = parser.parse_args()
    if args.action in ('direct', 'assemble') and sys.stdout.isatty():
        sys.exit('Use a private pipe to fcboard-lab for sensitive output')
    try:
        raw = parse(sys.stdin.buffer)
        if args.action == 'direct':
            require(args.controls and not args.mapping and not args.lines, 'direct requires only --controls')
            result = direct(raw, read_file(args.controls))
        elif args.action == 'panel':
            result = panel(normalize(raw))
        elif args.action == 'draft':
            result = draft(normalize(raw))
        else:
            require(args.mapping and args.lines, 'supply --map and --lines')
            selection = read_file(args.mapping, MAX_BYTES)
            targets = read_file(args.lines)
            if args.action == 'review':
                result = review(normalize(raw), selection, targets)
            else:
                require(args.controls, 'supply --controls')
                result = assemble(raw, selection, targets, read_file(args.controls))
        json.dump(result, sys.stdout, allow_nan=False, separators=(',', ':'))
        print()
    except Invalid as exc:
        sys.exit(str(exc))
    except (OSError, KeyError, TypeError, ValueError, AttributeError, RecursionError, OverflowError):
        sys.exit('invalid or missing offline projection, review or inventory')


if __name__ == '__main__':
    main()
