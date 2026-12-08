#!/usr/bin/env python3
"""Build Discrawl's private historical embedding projection from its native archive."""
import argparse
import base64
import concurrent.futures
import contextlib
import datetime
import fcntl
import hashlib
import json
import os
import signal
from pathlib import Path
import sqlite3
import subprocess
import time
import uuid
import tomllib

MODEL = "text-embedding-3-large"
DIMS = 3072
HISTORY = "message_embedding_history"
EVENTS = "message_events"
CURRENT = "messages"
MESSAGE_BASIS = "message_normalized_v1"
EVENT_BASIS = "event_authored_content_v1"
PAGE = 512
SCHEMA = """
CREATE TABLE IF NOT EXISTS embedding_history_meta(name TEXT PRIMARY KEY,value TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS embedding_history_scopes(table_name TEXT NOT NULL,scope_id TEXT NOT NULL,after_id TEXT NOT NULL,PRIMARY KEY(table_name,scope_id));
CREATE TABLE IF NOT EXISTS embedding_history_progress(kind TEXT PRIMARY KEY,after_row INTEGER NOT NULL);
CREATE TABLE IF NOT EXISTS embedding_history_bindings(
 kind TEXT NOT NULL,native_key TEXT NOT NULL,message_id TEXT NOT NULL,guild_id TEXT NOT NULL,channel_id TEXT NOT NULL,
 source_sha256 TEXT NOT NULL,record_sha256 TEXT NOT NULL,basis TEXT NOT NULL,input_sha256 TEXT NOT NULL,
 observed_at TEXT NOT NULL,source_row INTEGER NOT NULL,PRIMARY KEY(kind,native_key));
CREATE INDEX IF NOT EXISTS history_input_owners ON embedding_history_bindings(basis,input_sha256);
CREATE INDEX IF NOT EXISTS history_message_owners ON embedding_history_bindings(message_id);
CREATE INDEX IF NOT EXISTS history_value_fanout ON embedding_history_bindings(kind,basis,input_sha256,native_key);
CREATE INDEX IF NOT EXISTS history_parent_fanout ON embedding_history_bindings(kind,message_id,native_key);
CREATE INDEX IF NOT EXISTS history_channel_fanout ON embedding_history_bindings(channel_id,source_row);
CREATE INDEX IF NOT EXISTS history_guild_fanout ON embedding_history_bindings(guild_id,source_row);
CREATE TABLE IF NOT EXISTS embedding_history_values(
 basis TEXT NOT NULL,input_sha256 TEXT NOT NULL,input TEXT,model TEXT NOT NULL,dimensions INTEGER NOT NULL,
 embedding_blob BLOB,vector_sha256 TEXT,embedded_at TEXT,PRIMARY KEY(basis,input_sha256));
CREATE INDEX IF NOT EXISTS history_waiting ON embedding_history_values(basis,input_sha256) WHERE input IS NOT NULL;
CREATE TABLE IF NOT EXISTS embedding_history_gaps(kind TEXT NOT NULL,native_key TEXT NOT NULL,reason TEXT NOT NULL,PRIMARY KEY(kind,native_key));
CREATE TABLE IF NOT EXISTS embedding_history_changes(seq INTEGER PRIMARY KEY AUTOINCREMENT,kind TEXT NOT NULL,record_key TEXT NOT NULL);
CREATE TRIGGER IF NOT EXISTS history_value_orphan_d AFTER DELETE ON embedding_history_bindings BEGIN DELETE FROM embedding_history_values WHERE basis=old.basis AND input_sha256=old.input_sha256 AND NOT EXISTS(SELECT 1 FROM embedding_history_bindings WHERE basis=old.basis AND input_sha256=old.input_sha256); END;
CREATE TRIGGER IF NOT EXISTS history_value_orphan_u AFTER UPDATE OF basis,input_sha256 ON embedding_history_bindings WHEN (new.basis,new.input_sha256) IS NOT (old.basis,old.input_sha256) BEGIN DELETE FROM embedding_history_values WHERE basis=old.basis AND input_sha256=old.input_sha256 AND NOT EXISTS(SELECT 1 FROM embedding_history_bindings WHERE basis=old.basis AND input_sha256=old.input_sha256); END;
CREATE TRIGGER IF NOT EXISTS history_binding_insert AFTER INSERT ON embedding_history_bindings BEGIN INSERT INTO embedding_history_changes(kind,record_key) VALUES(new.kind,new.native_key); END;
CREATE TRIGGER IF NOT EXISTS history_binding_update AFTER UPDATE ON embedding_history_bindings BEGIN INSERT INTO embedding_history_changes(kind,record_key) VALUES(new.kind,new.native_key); END;
CREATE TRIGGER IF NOT EXISTS history_binding_delete AFTER DELETE ON embedding_history_bindings BEGIN INSERT INTO embedding_history_changes(kind,record_key) VALUES(old.kind,old.native_key); END;
CREATE TRIGGER IF NOT EXISTS history_vector_added AFTER INSERT ON embedding_history_values WHEN new.embedding_blob IS NOT NULL BEGIN INSERT INTO embedding_history_changes(kind,record_key) VALUES('value',json_array(new.basis,new.input_sha256)); END;
CREATE TRIGGER IF NOT EXISTS history_vector_deleted AFTER DELETE ON embedding_history_values WHEN old.embedding_blob IS NOT NULL BEGIN INSERT INTO embedding_history_changes(kind,record_key) VALUES('value',json_array(old.basis,old.input_sha256)); END;
CREATE TRIGGER IF NOT EXISTS history_vector_done AFTER UPDATE OF embedding_blob ON embedding_history_values WHEN new.embedding_blob IS NOT old.embedding_blob BEGIN INSERT INTO embedding_history_changes(kind,record_key) VALUES('value',json_array(new.basis,new.input_sha256)); END;
"""
def stamp():
    return datetime.datetime.now(datetime.timezone.utc).isoformat()
def sha(data):
    if isinstance(data,str):data=data.encode()
    return hashlib.sha256(data).hexdigest()
def key(*parts):
    return json.dumps(parts,ensure_ascii=False,separators=(',',':'))
def source_db(path):
    c=sqlite3.connect(path.as_uri()+'?mode=ro',uri=True,timeout=8)
    c.execute('pragma query_only=on')
    return c
def parameters():
    ap=argparse.ArgumentParser(description=__doc__)
    ap.add_argument('--source',type=Path,required=True);ap.add_argument('--store',type=Path,required=True)
    ap.add_argument('--binary',type=Path,required=True);ap.add_argument('--config',type=Path,required=True)
    ap.add_argument('--source-config',type=Path,required=True,help='Registered collector configuration supplying the current collection policy.')
    ap.add_argument('--workers',type=int,default=4);ap.add_argument('--batch-size',type=int,default=64)
    ap.add_argument('--warm-current',action='store_true',help='Stage current inputs for an independent native corpus migration.')
    ap.add_argument('--watch',action='store_true')
    return ap.parse_args()
def connect_dest(path):
    c=sqlite3.connect(path,timeout=30)
    c.execute('pragma journal_mode=wal');c.execute('pragma synchronous=normal')
    c.executescript(SCHEMA)
    return c
def statement(kind,where):
    parent_scope="""exists(select 1 from channels c join guilds g on g.id=c.guild_id
     where c.id=e.channel_id and c.guild_id=e.guild_id and c.deleted_at is null and c.collection_scope='allowed' and c.scope_policy=discrawl_active_policy() and g.deleted_at is null)"""
    if kind==EVENTS:
        return f"""select e.rowid,e.event_id,e.guild_id,e.channel_id,e.message_id,e.event_at,e.event_type,e.payload_json,
          m.id,m.guild_id,m.channel_id,m.deleted_at,{parent_scope} from message_events e left join messages m on m.id=e.message_id {where}"""
    if kind==HISTORY:
        return f"""select e.rowid,e.message_id,e.guild_id,e.channel_id,e.message_id,e.embedded_at,e.input_version,e.normalized_content,
          m.id,m.guild_id,m.channel_id,m.deleted_at,{parent_scope},e.provider,e.model from message_embedding_history e left join messages m on m.id=e.message_id {where}"""
    return f"""select e.rowid,e.id,e.guild_id,e.channel_id,e.id,e.updated_at,'',e.normalized_content,
          e.id,e.guild_id,e.channel_id,e.deleted_at,{parent_scope} from messages e {where}"""
def bind(kind,row,cap):
    rowid,native,guild,channel,mid,observed,typ,raw,parent,pguild,pchannel,deleted,allowed,*rest=row
    native_key=key(mid,*rest,typ,observed) if kind==HISTORY else key(native)
    reason=''
    if not parent or deleted:reason='missing_or_deleted_parent'
    elif not allowed:reason='channel_withheld'
    elif not guild or guild=='@me' or pguild!=guild or not channel or pchannel!=channel:reason='scope_mismatch'
    elif kind==EVENTS and typ not in ('create','update','upsert','snapshot','wiretap'):reason='non_content_event'
    text=raw
    basis=MESSAGE_BASIS
    if kind==HISTORY and typ!=MESSAGE_BASIS:reason='unsupported_historical_basis'
    if kind==EVENTS and not reason:
        basis=EVENT_BASIS
        try:obj=json.loads(raw)
        except (TypeError,ValueError):obj={}
        if not isinstance(obj,dict) or obj.get('id')!=mid or obj.get('channel_id')!=channel or obj.get('guild_id') not in (guild,None,''):reason='unbound_event_payload'
        else:text=obj.get('content')
    if not reason and (not isinstance(text,str) or not text.strip()):reason='no_original_text'
    if reason:return native_key,None,reason
    text_hash=sha(text);message_input=text[:cap];input_hash=sha(message_input)
    return native_key,(kind,native_key,mid,guild,channel,text_hash,sha(raw),basis,input_hash,observed,rowid,message_input),''
def publish(c,kind,native,binding,reason):
    if reason:
        c.execute('delete from embedding_history_bindings where kind=? and native_key=?',(kind,native))
        c.execute('insert into embedding_history_gaps values(?,?,?) on conflict(kind,native_key) do update set reason=excluded.reason where reason<>excluded.reason',(kind,native,reason))
        return
    *ref,text=binding
    c.execute('delete from embedding_history_gaps where kind=? and native_key=?',(kind,native))
    c.execute("""insert into embedding_history_values(basis,input_sha256,input,model,dimensions) values(?,?,?,?,?) on conflict do nothing""",(ref[7],ref[8],text,MODEL,DIMS))
    c.execute("""insert into embedding_history_bindings values(?,?,?,?,?,?,?,?,?,?,?)
      on conflict(kind,native_key) do update set message_id=excluded.message_id,guild_id=excluded.guild_id,channel_id=excluded.channel_id,
      source_sha256=excluded.source_sha256,record_sha256=excluded.record_sha256,basis=excluded.basis,input_sha256=excluded.input_sha256,
      observed_at=excluded.observed_at,source_row=excluded.source_row where (message_id,guild_id,channel_id,source_sha256,record_sha256,basis,input_sha256,observed_at,source_row)
      is not (excluded.message_id,excluded.guild_id,excluded.channel_id,excluded.source_sha256,excluded.record_sha256,excluded.basis,excluded.input_sha256,excluded.observed_at,excluded.source_row)""",ref)
def read_native(src,kind,parts):
    if kind==HISTORY:
        pred='e.message_id=? and e.provider=? and e.model=? and e.input_version=? and e.embedded_at=?'
    elif kind==EVENTS:pred='e.event_id=?'
    else:pred='e.id=?'
    return src.execute(statement(kind,'where '+pred),parts).fetchone()
def refresh(src,dest,kind,native,cap):
    row=read_native(src,kind,json.loads(native))
    if row:
        key_id,binding,reason=bind(kind,row,cap)
        publish(dest,kind,key_id,binding,reason)
    else:
        dest.execute('delete from embedding_history_bindings where kind=? and native_key=?',(kind,native))
        dest.execute('delete from embedding_history_gaps where kind=? and native_key=?',(kind,native))
def scan(src,dest,kind,cap):
    old=dest.execute('select after_row from embedding_history_progress where kind=?',(kind,)).fetchone()
    frontier=old[0] if old else 0
    rows=src.execute(statement(kind,'where e.rowid>? order by e.rowid limit ?'),(frontier,PAGE)).fetchall()
    if not rows:return False
    with dest:
        for row in rows:
            native,binding,why=bind(kind,row,cap)
            publish(dest,kind,native,binding,why)
        dest.execute('insert into embedding_history_progress values(?,?) on conflict(kind) do update set after_row=excluded.after_row',(kind,rows[-1][0]))
    return True
def recheck_native_changes(src,dest,cap,warm_current=False):
    state=dest.execute("select value from embedding_history_meta where name='source_cursor'").fetchone()
    through,gen=json.loads(state[0]) if state else (0,{})
    head,floor=src.execute('select max(compacted_through,coalesce((select max(seq) from change_log),0)),compacted_through from change_feed_meta').fetchone()
    current=dict(src.execute("select table_name,generation_id from change_feed_tables where table_name in ('messages','channels','guilds','message_embedding_history')"))
    with dest:
        if not state or through<floor or through>head or gen!=current:
            # Restart the paged owner audit as well as source scans. A replaced
            # snapshot can withdraw any previously exported key.
            dest.execute("delete from embedding_history_progress")
            dest.execute("insert into embedding_history_meta values('audit_row','0') on conflict(name) do update set value='0'")
            through=head
        else:
            for seq,table,native_key in src.execute("select seq,table_name,row_key from change_log where seq>? order by seq limit 512",(through,)):
                parts=json.loads(native_key);through=seq
                if table==HISTORY:refresh(src,dest,HISTORY,key(*parts),cap)
                elif table=='messages':
                    mid=parts[0]
                    if warm_current:refresh(src,dest,CURRENT,key(mid),cap)
                    # An old event can be restored by a parent eligibility change.
                    for kind in [HISTORY,EVENTS]:
                        for row in src.execute(statement(kind,'where e.message_id=?'),(mid,)):
                            k,b,r=bind(kind,row,cap);publish(dest,kind,k,b,r)
                    for kind,k in dest.execute('select kind,native_key from embedding_history_bindings where message_id=?',(mid,)).fetchall():refresh(src,dest,kind,k,cap)
                elif table in ('channels','guilds'):
                    # Only a change in collection admission needs an owner audit.
                    scope=str(parts[0]);name=f'scope/{table}/{scope}'
                    if table=='channels':ok=bool(src.execute("select exists(select 1 from channels c join guilds g on g.id=c.guild_id where c.id=? and c.deleted_at is null and c.collection_scope='allowed' and c.scope_policy=discrawl_active_policy() and g.deleted_at is null)",(scope,)).fetchone()[0])
                    else:ok=bool(src.execute('select exists(select 1 from guilds where id=? and deleted_at is null)',(scope,)).fetchone()[0])
                    last=dest.execute('select value from embedding_history_meta where name=?',(name,)).fetchone()
                    if not last or json.loads(last[0])!=ok:
                        dest.execute("insert into embedding_history_scopes values(?,?,'') on conflict(table_name,scope_id) do update set after_id=''",(table,scope))
                    dest.execute('insert into embedding_history_meta values(?,?) on conflict(name) do update set value=excluded.value',(name,json.dumps(ok)))
        dest.execute("insert into embedding_history_meta values('source_cursor',?) on conflict(name) do update set value=excluded.value",(json.dumps([through,current]),))
        sweep=dest.execute('select table_name,scope_id,after_id from embedding_history_scopes order by rowid limit 1').fetchone()
        if sweep:
            table,scope,after=sweep;col='channel_id' if table=='channels' else 'guild_id'
            parents=src.execute(f'select id from messages where {col}=? and id>? order by id limit ?', (scope,after,64)).fetchall()
            for (mid,) in parents:
                if warm_current:refresh(src,dest,CURRENT,key(mid),cap)
                for kind in [HISTORY,EVENTS]:
                    for row in src.execute(statement(kind,'where e.message_id=?'),(mid,)):
                        k,b,r=bind(kind,row,cap);publish(dest,kind,k,b,r)
            if len(parents)<64:dest.execute('delete from embedding_history_scopes where table_name=? and scope_id=?',(table,scope))
            else:dest.execute('update embedding_history_scopes set after_id=? where table_name=? and scope_id=?',(parents[-1][0],table,scope))
        audit=dest.execute("select value from embedding_history_meta where name='audit_row'").fetchone()
        if audit:
            batch=dest.execute('select rowid,kind,native_key from embedding_history_bindings where rowid>? order by rowid limit ?',(int(audit[0]),PAGE)).fetchall()
            for rid,kind,k in batch:refresh(src,dest,kind,k,cap)
            if len(batch)<PAGE:dest.execute("delete from embedding_history_meta where name='audit_row'")
            else:dest.execute("update embedding_history_meta set value=? where name='audit_row'",(str(batch[-1][0]),))
    return through<head or bool(sweep) or bool(audit)

def authorized_input(src,dest,basis,digest,text,cap):
    for kind,native,rowid in dest.execute('select kind,native_key,source_row from embedding_history_bindings where basis=? and input_sha256=?',(basis,digest)):
        row=src.execute(statement(kind,'where e.rowid=?'),(rowid,)).fetchone()
        if row:
            current,binding,why=bind(kind,row,cap)
            if current==native and not why and binding[7:9]==(basis,digest) and binding[-1]==text:return True
    return False
def produce(binary,config,inputs):
    task=subprocess.run([binary,'--config',config,'embed','history-batch'],input=json.dumps(inputs).encode(),stdout=subprocess.PIPE,stderr=subprocess.PIPE)
    if task.returncode:
        for code in (400,401,403,429,500,502,503,504):
            if f'history provider HTTP {code}'.encode() in task.stderr:raise RuntimeError(f'history provider HTTP {code}')
        raise RuntimeError('native history batch failed')
    reply=json.loads(task.stdout)
    if reply.get('model')!=MODEL or reply.get('dimensions')!=DIMS or len(reply['vectors'])!=len(inputs):raise ValueError('invalid native history batch identity')
    blobs=[base64.b64decode(v,validate=True) for v in reply['vectors']]
    if any(len(b)!=DIMS*4 for b in blobs):raise ValueError('invalid native history vector length')
    return blobs
def drain(src,dest,executor,args,cap,has_native):
    items=dest.execute('select basis,input_sha256,input from embedding_history_values where input is not null order by basis,input_sha256 limit ?',(args.batch_size*args.workers,)).fetchall()
    groups=[];batch=[]
    with dest:
        for basis,digest,text in items:
            if not authorized_input(src,dest,basis,digest,text,cap):
                dest.execute('delete from embedding_history_values where basis=? and input_sha256=? and input is not null',(basis,digest));continue
            if has_native and basis==MESSAGE_BASIS:
                row=src.execute("""select embedding_blob,vector_sha256,embedded_at from message_embeddings where provider='openai' and model=? and dimensions=? and input_version=? and input_sha256<>'' and input_sha256=? limit 1""",(MODEL,DIMS,basis,digest)).fetchone()
                if row and len(row[0])==DIMS*4 and sha(row[0])==row[1]:
                    dest.execute('update embedding_history_values set input=null,embedding_blob=?,vector_sha256=?,embedded_at=? where basis=? and input_sha256=?',(*row,basis,digest));continue
            batch.append((basis,digest,text))
            if len(batch)>=args.batch_size:groups.append(batch);batch=[]
    if batch:groups.append(batch)
    futures={executor.submit(produce,args.binary,args.config,[i[2] for i in group]):group for group in groups}
    errors=[]
    for future in concurrent.futures.as_completed(futures):
        group=futures[future]
        try:blobs=future.result()
        except Exception as error:errors.append(error);continue
        with dest:
            for (basis,digest,text),blob in zip(group,blobs):
                if not authorized_input(src,dest,basis,digest,text,cap):
                    dest.execute('delete from embedding_history_values where basis=? and input_sha256=? and input is not null',(basis,digest))
                    continue
                dest.execute('update embedding_history_values set input=null,embedding_blob=?,vector_sha256=?,embedded_at=? where basis=? and input_sha256=? and input is not null',(blob,sha(blob),stamp(),basis,digest))
    if errors:raise errors[0]
    return bool(items)
def main():
    args=parameters();os.umask(0o077)
    stopped=False
    def stop(signum,frame):
        nonlocal stopped
        stopped=True
    signal.signal(signal.SIGTERM,stop);signal.signal(signal.SIGINT,stop)
    if not 1<=args.batch_size<=256 or not 1<=args.workers:raise ValueError('invalid native batch configuration')
    if not args.source.is_file() or args.source.resolve()==args.store.resolve():raise ValueError('source and output must be distinct')
    cfg=tomllib.loads(args.config.read_text())['search']['embeddings'];cap=cfg.get('max_input_chars',12000)
    if not cfg.get('enabled') or cfg['model']!=MODEL or cfg['dimensions']!=DIMS or cfg['base_url']!='https://clawrouter.openclaw.ai/v1/native/openai/v1' or not isinstance(cap,int) or cap<=0:raise ValueError('unexpected enrolled model route')
    with args.store.with_suffix(args.store.suffix+'.lock').open('a') as lock:
        fcntl.flock(lock,fcntl.LOCK_EX|fcntl.LOCK_NB)
        with contextlib.closing(source_db(args.source.resolve())) as src,contextlib.closing(connect_dest(args.store)) as dest,concurrent.futures.ThreadPoolExecutor(max_workers=args.workers) as ex:
            st=args.source.stat();identity=json.dumps([st.st_dev,st.st_ino,MODEL,DIMS,cap])
            with dest:
                dest.execute("insert or ignore into embedding_history_meta values('identity',?)",(identity,))
                dest.execute("insert or ignore into embedding_history_meta values('feed_id',?)",(str(uuid.uuid4()),))
                dest.execute("insert or ignore into embedding_history_meta values('contract','discrawl.embedding-history.v1')")
                if dest.execute("select value from embedding_history_meta where name='identity'").fetchone()[0]!=identity:raise ValueError('historical source identity mismatch')
            policy='';policy_file=None
            src.create_function('discrawl_active_policy',0,lambda:policy,deterministic=True)
            kinds=[HISTORY,EVENTS]+([CURRENT] if args.warm_current else [])
            while not stopped:
                current=(args.source_config.stat().st_ino,args.source_config.stat().st_mtime_ns)
                if current!=policy_file:
                    observed=subprocess.check_output([args.binary,'--config',args.source_config,'embed','scope-policy'],text=True,stderr=subprocess.PIPE).strip()
                    if len(observed)!=64 or any(c not in '0123456789abcdef' for c in observed):raise ValueError('native collection policy unavailable')
                    previous=dest.execute("select value from embedding_history_meta where name='collection_policy'").fetchone()
                    if previous and previous[0]!=observed:
                        with dest:
                            dest.execute('delete from embedding_history_progress')
                            dest.execute("insert into embedding_history_meta values('audit_row','0') on conflict(name) do update set value='0'")
                    with dest:dest.execute("insert into embedding_history_meta values('collection_policy',?) on conflict(name) do update set value=excluded.value",(observed,))
                    policy,policy_file=observed,current
                advanced=recheck_native_changes(src,dest,cap,args.warm_current)
                scanned=[scan(src,dest,kind,cap) for kind in kinds]
                native=src.execute("select exists(select 1 from pragma_table_info('message_embeddings') where name='vector_sha256')").fetchone()[0]
                try:worked=drain(src,dest,ex,args,cap,native)
                except RuntimeError as error:
                    print(stamp(),str(error),flush=True)
                    if str(error) in ('history provider HTTP 401','history provider HTTP 403','history provider HTTP 400'):raise
                    time.sleep(8);continue
                if not any(scanned) and not worked and not advanced:
                    if not args.watch:break
                    time.sleep(12)
if __name__=='__main__':main()
