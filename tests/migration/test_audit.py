"""Run with python3 -B tests/migration/test_audit.py /path/to/offline-projects."""
import json
from pathlib import Path
import sys
import unittest
from unittest.mock import patch

sys.path.insert(0,str(Path(__file__).resolve().parents[2]/'tools/fcboard'))
import audit

BASE=Path(sys.argv.pop(1)).resolve() if len(sys.argv)>1 else Path(__file__).resolve().parents[3]


class AuditTest(unittest.TestCase):
    def test_source_contract(self):
        inventory=audit.inventory(BASE)
        self.assertEqual(inventory['drift'],[])
        self.assertFalse(inventory['production_authorized'])
        self.assertIn('/user/devices/heartbeat',inventory['gateway_routes'])
        self.assertIn('POST /api/v1/guest/payment/notify/{method}/{uuid}',inventory['board_routes'])
        self.assertIn('GET /api/v1/guest/payment/notify/{method}/{uuid}',inventory['board_routes'])
        self.assertEqual(set(inventory['node_routes']),audit.NODE)
        self.assertIn('/user/info',inventory['client_literals']['flutter'])
        self.assertNotIn('INSERT INTO',json.dumps(inventory))

    def test_missing_field_stops_acceptance(self):
        actual=Path.read_bytes
        def altered(path):
            src=actual(path)
            if path.name=='install.sql':
                src=src.replace(b'`commission_balance`',b'`unknown`')
            if path.name=='traffic.go' and path.parent.name=='node':
                src=src.replace(b'unconfirmed.json',b'no-longer-present')
            return src
        with patch.object(Path,'read_bytes',altered):
            report=audit.inventory(BASE)
        self.assertEqual(report['local_result'],'fail')
        self.assertIn('v2_user.commission_balance',report['drift'])
        self.assertIn('node_disk_queue',report['drift'])

    def test_no_data_or_column_defaults_exported(self):
        sql="CREATE TABLE `example` (`name` varchar(20) DEFAULT 'hidden', `reason` text) ENGINE=InnoDB; INSERT INTO `example` VALUES ('test', 'PRIVATE')"
        self.assertEqual(audit.mysql(sql),{'example':['name','reason']})
        sql='CREATE TABLE IF NOT EXISTS t (a text, b int); ALTER TABLE t ADD COLUMN IF NOT EXISTS c bigint;'
        self.assertEqual(audit.pg(sql),{'t':['a','b','c']})

    def test_no_silent_empty_contract(self):
        self.assertEqual(audit.missing_fields({}, {'users':'email id'}),['users.email','users.id'])


if __name__=='__main__':
    unittest.main(verbosity=2)
