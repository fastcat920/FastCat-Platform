#!/usr/bin/env python3
"""Offline source inventory. Never opens configuration files, databases or sockets."""
import argparse
import hashlib
import json
import re
import sys
from pathlib import Path

TABLES = {
    'v2_user': 'id email password password_algo password_salt banned deleted_at uuid token group_id plan_id expired_at u d transfer_enable device_limit speed_limit invite_user_id balance commission_balance is_admin is_staff created_at',
    'v2_plan': 'id group_id name transfer_enable reset_traffic_method device_limit speed_limit show renew',
    'v2_order': 'id user_id plan_id trade_no callback_no type status period total_amount paid_at balance_amount discount_amount refund_amount surplus_amount commission_status created_at',
    'v2_payment': 'id payment uuid',
    'v2_invite_code': 'id user_id code status',
    'v2_commission_ledger': 'id user_id amount balance_before balance_after source_key status',
    'v2_stat_user': 'id user_id u d server_rate record_at',
    'v2_server_group': 'id name',
}
DEST = {
    'accounts': 'id email plan_id expires secret used period suspended balance commission reset_at held_quota custom_quota',
    'orders': 'id account_id order_no op_key status quote paid payment_ref',
    'plans': 'id quota device_limit bandwidth_mbps',
    'usage_batches': 'agent_id batch_id grant_id up down',
    'money_ledger': 'account_id pocket delta after_value event reference',
    'sessions': 'device_id digest expires revoked',
    'devices': 'id account_id public_key revoked',
}
GATEWAY = {
    'dg_users': 'id business_user_id device_limit device_limit_override',
    'dg_devices': 'id user_id device_id_hash status revoked_at',
    'dg_sessions': 'id user_id device_id token_hash expires_at status',
}
NODE = {'/api/v1/server/UniProxy/user','/api/v1/server/UniProxy/push',
        '/api/v1/server/UniProxy/alive','/api/v2/server/config'}
# Review only names and logical columns. Runtime data or unrecognized text
# submitted as evidence must never end up in the report.
def missing_fields(actual, required):
    return [table+'.'+name for table, names in required.items()
            for name in names.split() if name not in actual.get(table, [])]

def mysql(sql):
    tables = {}
    for table, body in re.findall(r'CREATE TABLE\s+`(\w+)`\s*\((.*?)\)\s*ENGINE',sql,re.I|re.S):
        tables[table] = sorted(set(re.findall(
            r'`(\w+)`\s+(?:tinyint|smallint|bigint|mediumint|int|timestamp|varchar|char|enum|text|json|longtext|double|decimal|float|datetime|varbinary|mediumtext)\b',body,re.I)))
    return tables

def pg(sql):
    tables = {}
    clean = re.sub(r'--.*','',sql)
    for table, body in re.findall(r'CREATE TABLE (?:IF NOT EXISTS )?(\w+)\s*\((.*?)\)\s*[;`]',clean,re.S|re.I):
        tables[table] = set(re.findall(r'(?:^|,)\s*(\w+)\s+(?:bigserial|smallint|bigint|int|integer|text|boolean|timestamptz|bytea|jsonb|numeric)\b',body,re.I))
    for table, alter in re.findall(r'ALTER TABLE (\w+)\s+([^;]+);',clean,re.S|re.I):
        if table in tables:
            tables[table].update(re.findall(r'ADD COLUMN (?:IF NOT EXISTS )?(\w+)',alter,re.I))
    return {k:sorted(v) for k,v in tables.items()}

def inventory(base):
    paths = {}
    def read(file):
        file = Path(file)
        if file.is_symlink() or not file.resolve().is_relative_to(base):
            raise ValueError('unexpected input path')
        data = file.read_bytes()
        paths[str(file.relative_to(base))] = hashlib.sha256(data).hexdigest()
        return data.decode('utf-8-sig')
    old, new, app, node = (base / n for n in ['FC-Board','FastCat-Platform','FastCatAPP','FC-Node'])
    board = mysql(read(old/'database/install.sql'))
    migrations = [f.name for f in sorted((old/'database/migrations').rglob('*.php'))]
    holds = list((old/'database/migrations/custom').glob('*add_traffic_reset_hold.php'))
    for f in sorted((old/'database/migrations').rglob('*.php')):
        read(f)
    legacy = read(app/'device_gateway/main.go')
    gateway = pg(read(app/'device_gateway/store_postgres.go'))
    dest = pg('\n'.join(read(f) for f in sorted((new/'internal/control').glob('*.sql'))))
    errors = missing_fields(board, TABLES)+missing_fields(gateway,GATEWAY)+missing_fields(dest,DEST)
    routes = set()
    for family in ['Client','Guest','Passport','User']:
        src = read(old/('app/Http/Routes/V1/'+family+'Route.php'))
        for method, path in re.findall(r"\$router->(get|post|delete|put|patch)\s*\(\s*'([^']+)'",src,re.I):
            routes.add(method.upper()+' /api/v1/'+family.lower()+path)
        for methods,path in re.findall(r"\$router->match\(\[([^]]+)\],\s*'([^']+)'",src):
            for method in re.findall(r"'(\w+)'",methods):
                routes.add(method.upper()+' /api/v1/'+family.lower()+path)
    for required in ['POST /api/v1/passport/auth/login','GET /api/v1/user/info',
                     'GET /api/v1/client/subscribe','POST /api/v1/guest/payment/notify/{method}/{uuid}',
                     'POST /api/v1/user/order/save','GET /api/v1/user/order/fetch']:
        if required not in routes:
            errors.append(required)
    gateway_routes = sorted(set(re.findall(r'HandleFunc\(prefix\+"(/[^"]+)"',legacy)))
    observed = {}
    for platform, folder, ext in [('flutter','lib','dart'),('ios','ios/Native','swift'),('tvos','tvos','swift')]:
        endpoints = set()
        for f in sorted((app/folder).rglob('*.'+ext)):
            if f.is_symlink() or 'build' in f.parts or 'Pods' in f.parts:
                continue
            endpoints.update(re.findall(r"""["'](?:/api/v1)?(/(?:user|passport|auth|guest|client)/[a-zA-Z0-9_/-]+)""",read(f)))
        observed[platform] = sorted(endpoints)
        if not endpoints:
            errors.append(platform+' client endpoints')
    nsrc = read(node/'api/v2board/user.go')+read(node/'api/v2board/node.go')
    endpoints = sorted(set(re.findall(r'const path = "(/api/[^"]+)"',nsrc)))
    if set(endpoints) != NODE:
        errors.append('FC-Node routes')
    checks = [
        ('cache_session',old/'app/Services/AuthService.php',['USER_SESSIONS','auth_data']),
        ('gateway_session',app/'device_gateway/store_postgres.go',['dg_sessions','business_token_cipher']),
        ('device_gateway',old/'app/Http/Controllers/V1/User/PanelDeviceController.php',['services.device_gateway']),
        ('node_batch_id',node/'api/v2board/user.go',['X-Traffic-Batch-ID']),
        ('node_disk_queue',node/'node/traffic.go',['.pending.json','.unconfirmed.json','ReportUserTraffic(ctx, batch, id)']),
        ('usage_buffer',old/'app/Jobs/TrafficFetchJob.php',['v2board_upload_traffic','v2board_download_traffic',"['rate']"]),
        ('usage_flush',old/'app/Console/Commands/TrafficUpdate.php',['v2board_upload_traffic','v2board_download_traffic']),
        ('entry_policy',old/'app/Services/NodeEntryPoolService.php',['version']),
        ('legacy_reset',old/'app/Console/Commands/ResetTraffic.php',['resetByExpireYear','resetByExpireDay','2160000']),
        ('target_device',new/'internal/control/device_profile.sql',['device_roster','active_devices']),
        ('target_history',new/'internal/control/legacy_orders.go',['history:']),
        ('gateway_devices',app/'device_gateway/main.go',['/user/devices/heartbeat','/client/subscribe']),
    ]
    if len(holds)!=1 or 'traffic_reset_not_before' not in read(holds[0]):
        errors.append('traffic_reset_not_before')
    for key, path, needles in checks:
        content=read(path)
        if any(v not in content for v in needles):
            errors.append(key)
    identities = {
        'ios': ('ios/Runner.xcodeproj/project.pbxproj', 'PRODUCT_BUNDLE_IDENTIFIER = com.fastcat.app;'),
        'macos': ('macos/Runner/Configs/AppInfo.xcconfig', 'PRODUCT_BUNDLE_IDENTIFIER = com.fastcat.app'),
        'android': ('android/app/build.gradle.kts', 'applicationId = "com.fastcat.app"'),
        'linux': ('linux/CMakeLists.txt', 'APPLICATION_ID "com.fastcat.app"'),
        'windows': ('windows/CMakeLists.txt', 'BINARY_NAME'),
        'tvos': ('tvos/FastCatTV.xcodeproj/project.pbxproj', 'FASTCAT_TV_BUNDLE_IDENTIFIER'),
    }
    for k, (path, needle) in identities.items():
        if needle not in read(app/path):
            errors.append(k+' app identity')
    for f in ('apps/apple/project.yml','tools/apple.sh','apps/android/build.gradle'):
        read(new/f)
    seen = set().union(*observed.values())
    declared = {r.split(' /api/v1/',1)[-1] for r in routes}
    unclassified = [name for name in sorted(seen) if name not in gateway_routes and name[1:] not in declared]
    return {'source_revision':hashlib.sha256(json.dumps(paths,sort_keys=True).encode()).hexdigest(),
            'unclassified_literals':unclassified,'source_files':len(paths),'legacy_migrations':migrations,'legacy_install':board,
            'target_columns':{t:dest.get(t,[]) for t in DEST},'device_gateway':gateway,
            'board_routes':sorted(routes),'gateway_routes':gateway_routes,'node_routes':endpoints,
            'client_literals':observed,'drift':sorted(errors),
            'local_result':'fail' if errors else 'pass',
            'production_authorized':False}

def main():
    parser=argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--projects',type=Path,required=True)
    args=parser.parse_args()
    try:
        report=inventory(args.projects.resolve())
    except (ValueError,OSError) as e:
        sys.exit('Cannot inventory the local source set: '+type(e).__name__)
    print(json.dumps(report,indent=2,ensure_ascii=False,sort_keys=True))
    return int(bool(report['drift']))

if __name__=='__main__':
    sys.exit(main())
