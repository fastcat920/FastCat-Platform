"""Read-only conversion of mysqldump data and pg_dump plain COPY records."""
import datetime
import gzip
import io
import itertools
import json
import re
import sys

from normalize import MAX_BYTES, unique, COMMUNITY, FINANCIAL, TRAFFIC, NETWORK, GATEWAY, OPTIONAL_NETWORK
from line_review import direct

TABLES = {k for k in COMMUNITY | FINANCIAL | TRAFFIC | NETWORK if k.startswith('v2_')}
TABLES.update(('v2_user', 'v2_plan', 'v2_server_group'))
EXTRA = {'source', 'captured', 'controls', 'verified_sessions', 'opening_balances',
         'traffic_barriers', 'referral_terms', 'policy'}
ESC = {'n':'\n','t':'\t','r':'\r','b':'\b','0':'\0','Z':'\x1a','f':'\f','v':'\v'}
TOKEN = re.compile(r"""\s*(NULL|[-+]?\d+(?:\.\d+)?|'(?:[^'\\]|\\.|'')*')\s*([,)])""",re.I)


def ensure(condition):
    if not condition:
        raise ValueError('unsupported dump')


SQL_LIMIT = 2 << 30
UPLOAD_LIMIT = 256 << 20
LINE_LIMIT = 16 << 20


class Frame(io.RawIOBase):
    """Expose exactly one length-prefixed input, without reading the next."""
    def __init__(self, stream, size):
        self.stream, self.remaining = stream, size

    def readable(self):
        return True

    def readinto(self, buf):
        if not self.remaining:
            return 0
        n = self.stream.readinto(memoryview(buf)[:self.remaining])
        ensure(n)
        self.remaining -= n
        return n


def lines(stream):
    remaining = SQL_LIMIT
    first = True
    while True:
        limit = MAX_BYTES if first else LINE_LIMIT
        raw = stream.readline(min(remaining, limit) + 1)
        if not raw:
            return
        if len(raw) > remaining or len(raw) > limit:
            raise OverflowError
        remaining -= len(raw)
        decoded = raw.decode('utf-8-sig' if first else 'utf-8')
        if len(raw) > LINE_LIMIT and not decoded.lstrip().startswith('{'):
            raise OverflowError
        yield decoded
        first = False


def parse_file(data, parser):
    src = io.BufferedReader(io.BytesIO(data) if isinstance(data, bytes) else data)
    stream = gzip.GzipFile(fileobj=src) if src.peek(2).startswith(b'\x1f\x8b') else src
    records = lines(stream)
    for line in records:
        if not line.strip():
            continue
        if parser and not line.lstrip().startswith('{'):
            return parser(itertools.chain([line], records))
        head = line.encode()
        rest = stream.read(MAX_BYTES - len(head) + 1)
        if len(head) + len(rest) > MAX_BYTES:
            raise OverflowError
        return json.loads(head + rest, object_pairs_hook=unique)
    raise ValueError('empty backup')


def mysql(data):
    result, columns = {}, {}
    current = None
    for line in (io.StringIO(data) if isinstance(data, str) else data):
        line = line.strip()
        if not line or line.startswith(('--', '#')):
            continue
        if current:
            if line.startswith(')'):
                current = None
            elif line.startswith('`'):
                columns[current].append(line.split('`')[1])
            continue
        create = re.match(r'CREATE TABLE (?:IF NOT EXISTS )?`(\w+)`\s*\($',line,re.I)
        if create:
            current = create[1]
            ensure(current not in columns)
            columns[current] = []
            if current in TABLES|OPTIONAL_NETWORK:
                result[current] = []
            continue
        match = re.match(r'INSERT INTO `(\w+)`\s*(?:\(([^()]*)\)\s*)?VALUES\s*',line,re.I)
        if not match:
            ensure(not re.match(r'(INSERT|REPLACE|UPDATE|DELETE|LOAD|ALTER TABLE .* ADD COLUMN)\b',line,re.I))
            continue
        table = match[1]
        if table not in TABLES|OPTIONAL_NETWORK:
            continue
        fields = columns.get(table) if not match[2] else [s.strip(' `') for s in match[2].split(',')]
        ensure(fields and len(fields)==len(set(fields)))
        rows = result.setdefault(table, [])
        pos = match.end()
        while True:
            ensure(line[pos]=='(')
            pos+=1
            values=[]
            while True:
                token = TOKEN.match(line,pos)
                ensure(token)
                val=token[1]
                if val[0]=="'":
                    val=re.sub(r"\\(.)|''",lambda m: ESC.get(m[1],m[1]) if m[1] else "'",val[1:-1])
                elif val.upper()=='NULL':
                    val=None
                elif '.' not in val:
                    val=int(val)
                values.append(val)
                pos=token.end()
                if token[2]==')':
                    break
            ensure(len(fields)==len(values))
            rows.append(dict(zip(fields,values)))
            if line[pos:pos+1]==';':
                ensure(pos+1==len(line))
                break
            ensure(line[pos]==',')
            pos+=1
            while line[pos].isspace():
                pos+=1
    ensure(not current and 'v2_user' in result)
    return result


def postgres(data):
    result={}
    lines=iter(io.StringIO(data) if isinstance(data, str) else data)
    for line in lines:
        if not line.startswith('COPY '):
            continue
        match=re.fullmatch(r'COPY (?:public\.)?(\w+) \(([^()]*)\) FROM stdin;',line.strip())
        ensure(match)
        table=match[1]
        fields=[s.strip() for s in match[2].split(',')]
        ensure(len(set(fields))==len(fields))
        if table in GATEWAY:
            ensure(table not in result)
            result[table]=[]
        for line in lines:
            if line.rstrip('\r\n')==r'\.':
                break
            if table not in GATEWAY:
                continue
            vals=line.rstrip('\r\n').split('\t')
            ensure(len(fields)==len(vals))
            row={}
            for k,val in zip(fields,vals):
                if k.startswith(('last_ip','business_token','business_sub','subscribe_token_cipher','user_agent')):
                    continue
                if val==r'\N':
                    row[k]=None
                    continue
                v=re.sub(r'\\(.)',lambda m: ESC.get(m[1],m[1]),val)
                if k in ('device_limit','device_limit_override'):
                    v=int(v)
                elif k in ('last_login_at','last_seen_at','created_at','revoked_at','expires_at'):
                    v=re.sub(r'([+-]\d{2})$',r'\1:00',v)
                    dt=datetime.datetime.fromisoformat(v)
                    ensure(dt.tzinfo is not None)
                    v=int(dt.timestamp())
                row[k]=v
            result[table].append(row)
        else:
            raise ValueError('truncated COPY')
    ensure('dg_users' in result)
    return result


def convert(panel,devices,extra):
    return assemble(parse_file(panel, mysql), parse_file(devices, postgres),
                    parse_file(extra, None) if extra else {})


def assemble(old, dg, info):
    ensure(set(old)<=TABLES|OPTIONAL_NETWORK and set(dg)<=GATEWAY and set(info)<=EXTRA|{'entry_hosts'})
    missing=sorted((TABLES-set(old))|(GATEWAY-set(dg))|(EXTRA-set(info)))
    if missing:
        return dict(missing=missing, counts={k:len(v) for k,v in {**old,**dg}.items()})
    controls=info.pop('controls')
    return dict(snapshot=direct({**old,**dg,**info},controls))


def main():
    inputs=[]
    for parser in (mysql, postgres, None):
        header = sys.stdin.buffer.read(4)
        ensure(len(header) == 4)
        size = int.from_bytes(header, 'big')
        ensure(size <= UPLOAD_LIMIT)
        frame = Frame(sys.stdin.buffer, size)
        inputs.append({} if not parser and not size else parse_file(frame, parser))
        ensure(frame.remaining == 0)
    json.dump(assemble(*inputs),sys.stdout,allow_nan=False,separators=(',',':'))


if __name__=='__main__':
    main()
