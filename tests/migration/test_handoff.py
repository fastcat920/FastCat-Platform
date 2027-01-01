"""One frozen, synthetic FC-Board projection with independent raw counters."""
import json
import sys
import time
import unittest
from test_community import connected, normalize, Invalid
from totals import measure


def rehearsal():
    raw = connected()
    cut = int(time.time()) - 30
    delta = cut - raw['captured']
    raw['captured'] = cut
    for table, rows in raw.items():
        if not isinstance(rows, list):
            continue
        for row in rows:
            for key in ('created_at', 'updated_at', 'starts_at', 'started_at', 'ended_at',
                        'last_login_at', 'last_seen_at', 'expired_at', 'expires_at', 'paid_at', 'cut'):
                if row.get(key) and row[key] < 4102444800:
                    row[key] += delta
    raw['v2_stat_user'][0]['record_at'] = (cut + 8*3600)//86400*86400 - 8*3600
    raw['handoff'] = dict(
        source=raw['source'], captured=cut, control=measure(raw),
        groups=[dict(group_id=2, old_nodes=[dict(node_id=10, rate_bp=12500)],
                     lines=[dict(line_id='fcp-basic', rate_bp=12500)], change_review='')])
    return raw


class Handoff(unittest.TestCase):
    def test_controls(self):
        raw = rehearsal()
        normalized = normalize(raw)
        controls = normalized['handoff']['control']
        self.assertEqual(controls['users'], 1)
        self.assertEqual(controls['balance_cents'], 1500)
        self.assertEqual(controls['commission_cents'], 200)
        self.assertEqual(controls['up_bytes'] + controls['down_bytes'], 1164)
        self.assertEqual(controls['paid_orders'], 1)
        self.assertEqual(controls['channel_cents'], 1082)
        self.assertEqual(controls['articles'], 2)
        self.assertEqual(controls['receipts'], 1)
        self.assertEqual(normalized['handoff']['captured'], normalized['captured'])
        self.assertNotIn('do-not-export', json.dumps(normalized))

    def test_independent_totals(self):
        raw = rehearsal()
        raw['v2_user'][0]['balance'] += 1
        self.assertNotEqual(measure(raw), raw['handoff']['control'])
        self.assertEqual(normalize(raw)['handoff']['control']['balance_cents'], 1500)

    def test_bad_controls(self):
        raw = rehearsal()
        raw['v2_user'][0]['u'] = 1 << 63
        with self.assertRaises(ValueError):
            measure(raw)
        raw = rehearsal()
        raw['dg_devices'] = {}
        with self.assertRaises(ValueError):
            measure(raw)
        raw = rehearsal()
        del raw['v2_commission_log']
        with self.assertRaises(KeyError):
            measure(raw)

    def test_no_inferred_group_bindings(self):
        raw = rehearsal()
        raw['handoff'] = None
        with self.assertRaises(Invalid):
            normalize(raw)
        raw = rehearsal()
        raw['production'] = True
        with self.assertRaises(Invalid):
            normalize(raw)


if __name__ == '__main__':
    if sys.argv[1:] in (['--fixture'], ['--raw']):
        sample = rehearsal()
        if sys.argv[1] == '--raw':
            del sample['handoff']
            # Negative tests intentionally carry sentinel columns. Keep them
            # out of the portable field example used in the handover guide.
            for row in sample['dg_devices']:
                row.pop('last_ip', None)
            for row in sample['dg_sessions']:
                for col in ('business_token_cipher', 'subscribe_token_cipher', 'id'):
                    row.pop(col, None)
        print(json.dumps(sample))
    else:
        unittest.main(verbosity=2)
