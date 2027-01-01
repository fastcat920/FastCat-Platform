import json
import subprocess
import sys
import unittest

from test_handoff import rehearsal, normalize
from preflight import template, assess, PLATFORMS


def simulated_evidence(doc):
    # This exercises structure only. No branch in the tool authorizes a switch.
    data = template(doc)
    data['scope'] = 'production-readonly'
    for i, check in enumerate(data['checks'].values()):
        check.update(passed=True, unresolved=0, evidence_ref='test-record-'+str(i))
    return data


class Preflight(unittest.TestCase):
    def setUp(self):
        self.doc = normalize(rehearsal())

    def test_default_block(self):
        for evidence in (None, template(self.doc), dict(simulated_evidence(self.doc), scope='synthetic-loopback')):
            r = assess(self.doc, evidence)
            self.assertFalse(r['production_authorized'] or r['evidence_complete'])
            for name in ('node_10', 'group_2', 'line_fcp-basic', 'commissions_settled', 'traffic_drain',
                         'outstanding_benefits', 'backup_and_restore', 'rollback_deltas', 'single_writer'):
                self.assertIn(name, r['blockers'])
            for p in PLATFORMS:
                self.assertIn('upgrade_'+p, r['blockers'])

    def test_incomplete_or_unknown(self):
        for k, v in [('passed', 1), ('passed', False), ('unresolved', 1), ('unresolved', False),
                     ('evidence_ref', ''), ('evidence_ref', 'https://abc.invalid/')]:
            evidence = simulated_evidence(self.doc)
            evidence['checks']['traffic_drain'][k] = v
            self.assertEqual(assess(self.doc, evidence)['blockers'], ['traffic_drain'])
        evidence = simulated_evidence(self.doc)
        del evidence['checks']['upgrade_ios']
        self.assertEqual(assess(self.doc, evidence)['blockers'], ['upgrade_ios'])
        evidence['checks']['made_up'] = {}
        self.assertIn('unknown_checks', assess(self.doc, evidence)['blockers'])

    def test_no_authorization_or_reuse(self):
        evidence = simulated_evidence(self.doc)
        r = assess(self.doc, evidence)
        self.assertTrue(r['evidence_complete'])
        self.assertFalse(r['production_authorized'])
        self.assertEqual(r['status'], 'requires_independent_review')
        self.doc['rights']['members'][0]['upload'] += 1
        self.assertIn('different_snapshot', assess(self.doc, evidence)['blockers'])

    def test_cli_cannot_expose_credentials(self):
        cmd = [sys.executable, '-B', 'tools/fcboard/preflight.py']
        data = json.dumps(self.doc).encode()
        for params, payload, status in [([], data, 3), (['--template'], data, 0),
                                        ([], b'{"foo":"test","foo":42}', 2)]:
            r = subprocess.run(cmd + params, input=payload, capture_output=True)
            self.assertEqual(r.returncode, status)
            self.assertNotIn(b'example.invalid', r.stdout)
            self.assertNotIn(b'unknown-format', r.stdout)
            self.assertFalse(json.loads(r.stdout).get('production_authorized'))


if __name__ == '__main__':
    unittest.main(verbosity=2)
