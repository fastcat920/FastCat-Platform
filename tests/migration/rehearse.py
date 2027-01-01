"""End-to-end CLI rehearsal. Never consumes real source rows or credentials."""
import copy
import json
from pathlib import Path
import subprocess
import sys

from test_handoff import rehearsal
from line_review import read_file, assemble, direct
from preflight import assess


def checked(ok, name):
    if not ok:
        sys.exit('Rehearsal failed at ' + name)


def main():
    exe = Path(sys.argv[1]).resolve(strict=True)
    raw = rehearsal()
    review = raw.pop('handoff')
    totals = review.pop('control')
    path = Path(__file__).parent/'testdata'/'lines.json'
    targets = read_file(path)
    combined = assemble(raw, review, targets, totals)

    def invoke(data, inventory=True, fail=None):
        command = [str(exe)]
        if inventory:
            command.extend(['--rehearse', str(path)])
        run = subprocess.run(command, input=json.dumps(data).encode(), capture_output=True, timeout=300)
        for sensitive in (b'example.invalid', b'do-not-export', b'unknown-format', b'GiftCard00009999',
                          b'device_hash', b'password', b'postgres://'):
            checked(sensitive not in run.stdout + run.stderr, 'redaction')
        if fail:
            checked(run.returncode > 0, 'fail closed')
            if run.stdout:
                issues = json.loads(run.stdout)['issues']
                checked(any(x['code'] == fail for x in issues), 'expected blocker ' + fail)
            else:
                checked(fail == 'arguments', 'missing diagnostic ' + fail)
            return
        checked(not run.returncode, 'synthetic import')
        return json.loads(run.stdout)

    pending = direct(raw, totals)
    result = invoke(pending, False)
    checked(result['replay_verified'] and result['reconciliation']['opening_verified']
            and result['report']['pending_fcp_groups'] == 1 and not result['complete_rehearsal']
            and not result['production_authorized'], 'direct groups')
    checked(assess(pending)['status'] == 'blocked', 'missing native coverage')
    invoke(combined, False, 'arguments')
    partial = copy.deepcopy(combined)
    del partial['handoff']
    invoke(partial, fail='arguments')
    for key, error in [('groups', 'missing_native_group_map'), ('multiplier', 'access_or_rate_change_unreviewed'),
                       ('line', 'native_line_unavailable_or_rate_changed'), ('balance', 'source_totals_mismatch')]:
        bad = copy.deepcopy(combined)
        group = bad['handoff']['groups'][0]
        if key == 'groups':
            bad['handoff']['groups'] = []
        elif key == 'multiplier':
            group['lines'] = [dict(line_id='fcp-other', rate_bp=10000)]
        elif key == 'line':
            group['lines'][0]['line_id'] = 'missing'
        else:
            bad['handoff']['control']['balance_cents'] += 1
        invoke(bad, fail=error)
    result = invoke(combined)
    summary = result['reconciliation']
    checked(result['replay_verified'] and result['disposable_lab'] and result['complete_rehearsal']
            and result['synthetic_lines'] and not result['production_authorized'], 'lab boundary')
    checked(summary['checks'] >= 39 and summary['opening_verified'] and summary['differences'] == []
            and not summary['production_authorized'], 'reconciliation')
    checked(result['report']['native_bindings'] == 1 and result['report']['channel_paid_cents'] == 1082,
            'accounting and grants')
    blocked = assess(combined)
    checked(blocked['status'] == 'blocked' and not blocked['production_authorized'], 'real evidence unavailable')
    print(json.dumps(dict(cli=result, negative_cases=6, live_gate=blocked), separators=(',', ':')))


if __name__ == '__main__':
    main()
