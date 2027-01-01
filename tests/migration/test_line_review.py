import copy
import io
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest

from test_handoff import rehearsal, normalize, Invalid, measure
from line_review import panel, draft, review, assemble, parse, read_file


class Mapping(unittest.TestCase):
    def setUp(self):
        self.raw = rehearsal()
        handoff = self.raw.pop("handoff")
        self.control = handoff.pop("control")
        self.selection = handoff
        self.doc = normalize(self.raw)
        self.path = Path(__file__).parent/'testdata'/'lines.json'
        self.targets = read_file(self.path)

    def test_panel(self):
        data = panel(self.doc)
        self.assertEqual(data['draft'], draft(self.doc))
        self.assertEqual(data['summary'], [dict(group_id=2, name='测试组', assigned=1, eligible=1)])
        self.assertEqual(set(data), {'summary', 'draft'})
        for token in ('example.invalid', 'user_id', 'password', 'token', 'dg_', 'session'):
            self.assertNotIn(token, json.dumps(data))
        self.doc['users'][0]['banned'] = True
        self.assertEqual(panel(self.doc)['summary'][0]['eligible'], 0)

    def test_draft(self):
        template = draft(self.doc)
        self.assertEqual(template['groups'][0]['old_nodes'], [{'node_id': 10, 'rate_bp': 12500}])
        self.assertEqual(template['groups'][0]['lines'], [])
        self.assertEqual(template['groups'][0]['change_review'], '')
        for token in ('example.invalid', 'user_id', 'password', 'token', 'dg_', 'session', 'fcp-basic'):
            self.assertNotIn(token, json.dumps(template))
        with self.assertRaises(Invalid):
            review(self.doc, template, self.targets)

    def test_report(self):
        report = review(self.doc, self.selection, self.targets)
        self.assertFalse(report['production_authorized'])
        first = report['groups'][0]
        self.assertEqual((first['assigned'], first['eligible'], first['difference']), (1, 1, False))
        for k, v in [('expires', self.doc['captured']), ('quota', 1)]:
            doc = copy.deepcopy(self.doc)
            doc['rights']['members'][0][k] = v
            self.assertEqual(review(doc, self.selection, self.targets)['groups'][0]['eligible'], 0)
        self.assertEqual(assemble(self.raw, self.selection, self.targets, self.control)['handoff']['control'],
                         measure(self.raw))
        for extra in (True, -1, 2):
            with self.assertRaises(Invalid):
                assemble(self.raw, self.selection, self.targets, dict(self.control, users=extra))

    def test_approval(self):
        group = self.selection['groups'][0]
        group['lines'] = [dict(line_id='fcp-other', rate_bp=10000)]
        with self.assertRaises(Invalid):
            review(self.doc, self.selection, self.targets)
        group['change_review'] = 'review-002'
        first = review(self.doc, self.selection, self.targets)['groups'][0]
        self.assertTrue(first['difference'] and first['review_recorded'])
        self.assertEqual(first['previous_rates_bp'], [12500])
        self.assertEqual(first['target_rates_bp'], [10000])
        for key, value in [('enabled', False), ('rate_bp', 9999), ('line_id', 'other')]:
            targets = copy.deepcopy(self.targets)
            targets['lines'][1][key] = value
            with self.assertRaises(Invalid):
                review(self.doc, self.selection, targets)

    def test_complete_membership(self):
        g = self.selection['groups'][0]
        for groups in ([], [g, g], [dict(g, group_id=3)], [dict(g, old_nodes=[])],
                       [dict(g, old_nodes=[dict(node_id=10, rate_bp=10000)])],
                       [dict(g, lines=g['lines']*2)], [dict(g, change_review='whitespace ')]):
            with self.assertRaises(Invalid):
                review(self.doc, dict(self.selection, groups=groups), self.targets)
        for key, value in [('source', 'other'), ('captured', self.doc['captured']-1), ('extra', 1)]:
            with self.assertRaises(Invalid):
                review(self.doc, dict(self.selection, **{key: value}), self.targets)

    def test_raw_example(self):
        sample = subprocess.run([sys.executable, '-B', 'tests/migration/test_handoff.py', '--raw'],
                                check=True, capture_output=True).stdout
        for forbidden in (b'do-not-export', b'last_ip', b'_cipher', b'"handoff"'):
            self.assertNotIn(forbidden, sample)
        proposal = draft(normalize(json.loads(sample)))
        self.assertEqual(proposal['groups'], draft(self.doc)['groups'])
        self.assertEqual(measure(json.loads(sample)), self.control)

    def test_cli(self):
        def call(action, *args):
            return subprocess.run([sys.executable, '-B', 'tools/fcboard/line_review.py', action, *args],
                                  check=True, input=json.dumps(self.raw).encode(), capture_output=True).stdout
        self.assertEqual(json.loads(call('draft')), draft(self.doc))
        with tempfile.TemporaryDirectory() as tmp:
            mapping = Path(tmp)/'review.json'
            mapping.write_text(json.dumps(self.selection))
            totals = Path(tmp)/'totals.json'
            totals.write_text(json.dumps(self.control))
            params = ['--map', str(mapping), '--lines', str(self.path)]
            self.assertEqual(json.loads(call('review', *params)), review(self.doc, self.selection, self.targets))
            self.assertEqual(json.loads(call('assemble', *params, '--controls', str(totals))),
                             assemble(self.raw, self.selection, self.targets, self.control))
            os.symlink(mapping, Path(tmp)/'link')
            with self.assertRaises(OSError):
                read_file(Path(tmp)/'link')
        with self.assertRaises(Invalid):
            parse(io.BytesIO(b'{"g":1,"g":2}'))
        with self.assertRaises(Invalid):
            parse(io.BytesIO(b'{"g":1}'), 6)


if __name__ == '__main__':
    unittest.main(verbosity=2)
