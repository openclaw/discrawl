import concurrent.futures
import json
import pathlib
import runpy
import sqlite3
import tempfile
import unittest
from unittest.mock import patch

MODULE=runpy.run_path(str(pathlib.Path(__file__).with_name('embedding-history.py')))
globals().update({k:MODULE[k] for k in ['SCHEMA','scan','drain','recheck_native_changes','MESSAGE_BASIS','EVENT_BASIS','HISTORY','EVENTS','CURRENT','sha']})

class HistoryContractTests(unittest.TestCase):
    def setUp(self):
        self.tmp=tempfile.TemporaryDirectory();self.addCleanup(self.tmp.cleanup)
        self.src=sqlite3.connect(':memory:');self.addCleanup(self.src.close)
        self.src.create_function('discrawl_active_policy',0,lambda:'allowed-policy')
        self.src.executescript("""
          create table messages(id text primary key,guild_id,channel_id,normalized_content,updated_at,deleted_at);
          create table channels(id text primary key,guild_id,deleted_at,collection_scope,scope_policy);
          create table guilds(id text primary key,deleted_at);
          create table message_events(event_id integer primary key,guild_id,channel_id,message_id,event_at,event_type,payload_json);
          create table message_embedding_history(message_id,provider,model,input_version,embedded_at,guild_id,channel_id,normalized_content);
          create table change_feed_meta(compacted_through);insert into change_feed_meta values(0);
          create table change_feed_tables(table_name,generation_id);
          create table change_log(seq integer primary key,table_name,row_key);
          insert into guilds values('g',null);
          insert into channels values('c','g',null,'allowed','allowed-policy');
          insert into messages values('m','g','c','snow ✓ historical now','2026-01-02',null);
          insert into message_embedding_history values('m','openai','text-embedding-3-small','message_normalized_v1','2026-01-01','g','c','snow ✓ old');
        """)
        body=json.dumps(dict(id='m',guild_id='g',channel_id='c',content='snow ✓ archived'))
        self.src.execute("insert into message_events values(1,'g','c','m','2026-01-01','update',?)",(body,))
        self.dest=MODULE['connect_dest'](pathlib.Path(self.tmp.name)/'out.sqlite');self.addCleanup(self.dest.close)
    def ingest(self):
        recheck_native_changes(self.src,self.dest,8,True)
        for kind in (HISTORY,EVENTS,CURRENT):scan(self.src,self.dest,kind,8)
    def test_source_record_bindings_replay_scope_and_withdrawal(self):
        self.src.execute("insert into message_events values(2,'g','c','m','2026-01-01','delete','{}')")
        self.ingest()
        rows=self.dest.execute('select kind,native_key,basis,input_sha256 from embedding_history_bindings order by kind').fetchall()
        self.assertEqual([x[0] for x in rows],[HISTORY,EVENTS,CURRENT])
        self.assertEqual(rows[1],(EVENTS,'[1]',EVENT_BASIS,sha('snow ✓ a')))
        self.assertEqual(self.dest.execute('select reason from embedding_history_gaps').fetchone(),('non_content_event',))
        head=self.dest.execute('select max(seq) from embedding_history_changes').fetchone()
        self.ingest();self.assertEqual(head,self.dest.execute('select max(seq) from embedding_history_changes').fetchone())
        self.src.execute("update channels set scope_policy='obsolete'")
        self.src.execute("insert into change_log values(1,'channels','[\"c\"]')")
        self.ingest()
        self.assertEqual(self.dest.execute('select count(*) from embedding_history_bindings').fetchone(),(0,))
        self.assertEqual(self.dest.execute('select count(*) from embedding_history_values').fetchone(),(0,))
        self.src.execute("update channels set scope_policy='allowed-policy'")
        self.src.execute("insert into change_log values(2,'channels','[\"c\"]')")
        self.ingest();self.assertEqual(self.dest.execute('select count(*) from embedding_history_bindings').fetchone(),(3,))
        self.src.execute("update messages set deleted_at='2026-01-03'")
        self.src.execute("insert into change_log values(3,'messages','[\"m\"]')")
        self.ingest();self.assertEqual(self.dest.execute('select count(*) from embedding_history_bindings').fetchone(),(0,))
    def test_provider_completion_requires_still_eligible_source(self):
        self.ingest()
        class Args:batch_size=4;workers=1;binary='fixture';config='fixture'
        def revoked(_binary,_config,texts):
            return [b'\x01'*(3072*4) for _ in texts]
        # Withdraw after dispatch but before publication. Both authorizations
        # run in the producer thread. This sqlite fixture does not cross threads.
        original=drain.__globals__['authorized_input'];checked=0
        def authorize(*args):
            nonlocal checked
            checked+=1
            if checked==4:self.src.execute("update messages set deleted_at='2026-01-03'")
            return original(*args)
        with patch.dict(drain.__globals__,produce=revoked,authorized_input=authorize),concurrent.futures.ThreadPoolExecutor(max_workers=1) as executor:
            drain(self.src,self.dest,executor,Args,8,False,lambda:None,lambda group:[True]*len(group))
        self.assertEqual(self.dest.execute('select count(embedding_blob) from embedding_history_values').fetchone(),(0,))
    def test_standing_unjournaled_event_audit(self):
        self.ingest()
        self.src.execute("delete from message_events where event_id=1")
        MODULE['audit_events'](self.src,self.dest,8,now=1000000)
        self.assertEqual(self.dest.execute('select count(*) from embedding_history_bindings where kind=?',(EVENTS,)).fetchone(),(0,))
        self.src.execute("insert into message_events values(1,'g','c','m','2026-01-01','update',?)",(json.dumps(dict(id='m',channel_id='c',guild_id='g',content='edited')),))
        MODULE['audit_events'](self.src,self.dest,8,now=1000031)
        self.assertEqual(self.dest.execute('select source_sha256 from embedding_history_bindings where kind=?',(EVENTS,)).fetchone(),(sha('edited'),))
    def test_bad_provider_input_isolated(self):
        run=MODULE['deliver']
        def fake(binary,config,items):
            if 'bad' in items:raise RuntimeError('history provider HTTP 400')
            return [b'ok']*len(items)
        group=[('basis',s,s) for s in ['good','bad','fine']]
        with patch.dict(run.__globals__,produce=fake):
            self.assertEqual(run('b','c',group,lambda:None,lambda items:[True]*len(items)),[b'ok',None,b'ok'])
    def test_400_retry_rechecks_revoked_owner(self):
        run=MODULE['deliver'];sent=[]
        def provider(binary,config,texts):
            sent.append(texts)
            if len(sent)==1:raise RuntimeError('history provider HTTP 400')
            return [b'ok']*len(texts)
        def owners(group):return [not sent or item[2]!='withdraw' for item in group]
        group=[('basis',s,s) for s in ['withdraw','allowed']]
        with patch.dict(run.__globals__,produce=provider):
            self.assertEqual(run('b','c',group,lambda:None,owners),[False,b'ok'])
        self.assertEqual(sent,[['withdraw','allowed'],['allowed']])
    def test_unknown_archive_is_never_migrated(self):
        tmp=pathlib.Path(self.tmp.name)/'unrelated.sqlite'
        c=sqlite3.connect(tmp);c.execute('create table preserved(v)');c.close()
        with self.assertRaises(ValueError):MODULE['connect_dest'](tmp,'new identity')
        c=sqlite3.connect(tmp);self.assertEqual(c.execute("select name from sqlite_schema where type='table'").fetchall(),[('preserved',)]);c.close()
if __name__=='__main__':unittest.main()
