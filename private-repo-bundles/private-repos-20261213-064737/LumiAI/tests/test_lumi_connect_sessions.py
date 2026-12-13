from __future__ import annotations
import json
import tempfile
import threading
import time
import unittest
from pathlib import Path
from unittest.mock import patch
from urllib.parse import parse_qs, urlencode, urlsplit
import httpx
from toxicai import lumi_connect as connect

class SessionTests(unittest.TestCase):
    def setUp(self):
        temp=tempfile.TemporaryDirectory();self.addCleanup(temp.cleanup)
        self.root=Path(temp.name);self.secrets={}
        home=connect.use_home(self.root);home.__enter__();self.addCleanup(home.__exit__,None,None,None)
        patches=[patch.object(connect,'LOCK_PATH',self.root/'lumi-connect'/'session.lock'),
                 patch.object(connect,'get_secret',side_effect=lambda key:self.secrets.get(key,'')),
                 patch.object(connect,'set_secret',side_effect=lambda key,value:self.secrets.__setitem__(key,value)),
                 patch.object(connect,'delete_secret',side_effect=lambda key:self.secrets.pop(key,None)),
                 patch.object(connect,'_reset_route')]
        for p in patches:p.start();self.addCleanup(p.stop)
        self.data={'host_id':'urn:uuid:test','active_account':'account-a','accounts':{'account-a':{
            'label':'Owner · a','client_id':'client-a','subject':'sub-a','email':'owner@example.test',
            'access_token':'ACCESS_SECRET','refresh_token':'REFRESH_SECRET','id_token':'ID_SECRET',
            'expires_at':time.time()+3600,'scopes':['resource.invoke','chatgpt.tokens.use.direct']}}}
        connect._save(self.data)

    def test_tokens_stay_in_the_keychain_and_out_of_files_and_status(self):
        raw=connect._meta_path().read_text()
        for value in ['ACCESS_SECRET','REFRESH_SECRET','ID_SECRET']:
            self.assertNotIn(value,raw);self.assertNotIn(value,repr(connect.status()))
        self.assertEqual(self.secrets['acct:account-a:access_token'],'ACCESS_SECRET')
        self.assertEqual(self.secrets['acct:account-a:refresh_token'],'REFRESH_SECRET')
        self.assertEqual(self.secrets['acct:account-a:id_token'],'ID_SECRET')
        loaded=connect._load()['accounts']['account-a']
        self.assertEqual(loaded['access_token'],'ACCESS_SECRET')
        self.assertEqual(loaded['client_id'],'client-a')
        self.assertFalse(connect._legacy_path().exists())
        self.assertEqual(connect._meta_path().stat().st_mode & 0o777, 0o600)

    def test_corrupt_account_list_is_not_overwritten(self):
        path=connect._meta_path();path.write_text('{not json')
        with self.assertRaises(connect.ConnectError):connect.status()
        self.assertEqual(path.read_text(),'{not json')

    def test_account_file_containing_a_token_is_refused(self):
        path=connect._meta_path()
        path.write_text(json.dumps({'host_id':'','active_account':'a','accounts':{'a':{'label':'x','access_token':'LEAK'}}}))
        with self.assertRaises(connect.ConnectError):connect.status()
        self.assertIn('LEAK',path.read_text())

    def test_legacy_encrypted_session_moves_tokens_into_the_keychain(self):
        from cryptography.fernet import Fernet
        key=Fernet.generate_key().decode();self.secrets.clear();self.secrets[connect.STORE_KEY]=key
        legacy=connect._legacy_path();legacy.parent.mkdir(parents=True,exist_ok=True)
        payload={'host_id':'urn:uuid:legacy','active_account':'legacy-a','accounts':{'legacy-a':{
            'label':'Legacy','client_id':'client-legacy','access_token':'LEGACY_ACCESS',
            'refresh_token':'LEGACY_REFRESH','id_token':'LEGACY_ID'}}}
        legacy.write_bytes(Fernet(key.encode()).encrypt(json.dumps(payload).encode()))
        connect._meta_path().unlink()
        loaded=connect._load()['accounts']['legacy-a']
        self.assertEqual(loaded['access_token'],'LEGACY_ACCESS')
        self.assertEqual(self.secrets['acct:legacy-a:refresh_token'],'LEGACY_REFRESH')
        text=connect._meta_path().read_text()
        for value in ['LEGACY_ACCESS','LEGACY_REFRESH','LEGACY_ID']:self.assertNotIn(value,text)
        self.assertFalse(legacy.exists())
        self.assertEqual(loaded['client_id'],'client-legacy')

    def test_locked_legacy_file_is_left_in_place(self):
        legacy=connect._legacy_path();legacy.parent.mkdir(parents=True,exist_ok=True)
        legacy.write_bytes(b'not-a-token');connect._meta_path().unlink()
        self.secrets.pop(connect.STORE_KEY,None)
        with self.assertRaises(connect.ConnectError):connect._load()
        self.assertTrue(legacy.is_file());self.assertFalse(connect._meta_path().exists())

    def test_catalog_uses_only_visible_account_models(self):
        with patch.object(connect,'_json_request',return_value={'models':[
            {'slug':'shown','display_name':'Shown','visibility':'list'},
            {'slug':'hidden','visibility':'hide'}]}) as request:
            self.assertEqual(connect.list_models(),[{'slug':'shown','display_name':'Shown'}])
        self.assertEqual(request.call_args.args,('GET',connect.RESOURCE+'/models'))

    def test_refresh_rotation_is_persisted_as_one_encrypted_record(self):
        self.data['accounts']['account-a']['expires_at']=0;connect._save(self.data)
        with patch.object(connect,'_json_request',return_value={'access_token':'NEW_ACCESS','refresh_token':'NEW_REFRESH',
                'token_type':'Bearer','expires_in':1000}) as request:
            with connect._session() as data:
                self.assertEqual(connect._access(data),'NEW_ACCESS')
        saved=connect._load()['accounts']['account-a']
        self.assertEqual(saved['refresh_token'],'NEW_REFRESH')
        self.assertEqual(request.call_args.kwargs['data']['client_id'],'client-a')
        self.assertNotIn('scope',request.call_args.kwargs['data'])

    def test_known_auth_rejection_marks_disconnected_and_preserves_registration(self):
        with patch.object(connect,'_models',side_effect=connect._error(401)), self.assertRaises(connect.ConnectError):
            connect.list_models()
        self.assertFalse(connect.status()['connected'])
        self.assertEqual(connect._load()['accounts']['account-a']['client_id'],'client-a')

    def test_disconnect_attempts_revocation_clears_tokens_keeps_host_and_client(self):
        with patch.object(connect,'_revoke',return_value=False) as revoke:
            result=connect.disconnect()
        revoke.assert_called_once();self.assertIn('not confirmed',result['warning'])
        saved=connect._load();self.assertEqual(saved['host_id'],'urn:uuid:test')
        self.assertEqual(saved['accounts']['account-a']['client_id'],'client-a')
        self.assertNotIn('refresh_token',saved['accounts']['account-a'])
        self.assertFalse(result['connected'])

    def test_actual_responses_request_uses_supported_plan_fields_and_completed_stream(self):
        captured = []
        def respond(request):
            captured.append(request)
            return httpx.Response(200, headers={"content-type":"text/event-stream"},
                text='data: {"type":"response.output_text.delta","delta":"Hello"}\n\n'
                     'data: {"type":"response.completed"}\n\n')
        with patch.object(connect, '_models', return_value=[{'slug':'eligible'}]), \
                patch.object(connect, '_client', side_effect=lambda: httpx.Client(transport=httpx.MockTransport(respond))):
            answer = connect.chat('eligible', 'Lumi instructions', [{'role':'user','content':'question'}], account_id='account-a')
        self.assertEqual(answer, 'Hello')
        request = captured[0]
        self.assertEqual(str(request.url), connect.RESOURCE+'/responses')
        self.assertEqual(request.headers['authorization'], 'Bearer ACCESS_SECRET')
        payload = json.loads(request.content)
        self.assertEqual(set(payload), {'model','instructions','input','store','stream'})
        self.assertIs(payload['store'], False);self.assertIs(payload['stream'], True)
        self.assertEqual(payload['instructions'], 'Lumi instructions')
        self.assertEqual(len(captured), 1)

    def test_usage_failure_after_text_is_not_a_success_and_has_no_second_request(self):
        requests = []
        def respond(request):
            requests.append(request)
            return httpx.Response(200, text='data: {"type":"response.output_text.delta","delta":"partial"}\n\n'
                'data: {"type":"response.failed","response":{"error":{"code":"subscription_sharing_usage_limit_exceeded"}}}\n\n')
        with patch.object(connect, '_models', return_value=[{'slug':'eligible'}]), \
                patch.object(connect, '_client', side_effect=lambda: httpx.Client(transport=httpx.MockTransport(respond))), \
                self.assertRaisesRegex(connect.ConnectError, 'limit'):
            connect.chat('eligible', '', [{'role':'user','content':'q'}], account_id='account-a')
        self.assertEqual(len(requests),1)

    def test_foreign_account_selection_cannot_use_old_consent(self):
        with patch.object(connect,'_models') as models, self.assertRaises(connect.ConnectError):
            connect.chat('model','persona',[{'role':'user','content':'q'}],account_id='account-b')
        models.assert_not_called()

    def test_missing_grant_and_malformed_expiry_rejected(self):
        for body in [dict(access_token='a',refresh_token='r',expires_in=1000,token_type='Bearer',scope='openid'),
                     dict(access_token='a',refresh_token='r',expires_in='nan',token_type='Bearer',scope=connect.SCOPES)]:
            with self.subTest(body=body),self.assertRaises(connect.ConnectError):connect._tokens(body)

    def test_complete_native_oauth_is_mocked_offline_and_stores_only_after_validation(self):
        captured={};threads=[]
        def browser(url):
            query=parse_qs(urlsplit(url).query);captured.update(query)
            callback=query['redirect_uri'][0]+'?'+urlencode({'code':'one-time-code','state':query['state'][0],'client_id':'new-client'})
            def deliver():
                with httpx.Client(trust_env=False) as client:
                    captured['callback_status']=client.get(callback).status_code
            thread=threading.Thread(target=deliver);thread.start();threads.append(thread)
            return True
        response={'access_token':'new-a','refresh_token':'new-r','id_token':'new-id','scope':connect.SCOPES,'expires_in':3600,'token_type':'Bearer'}
        with patch.object(connect,'_open_sign_in',side_effect=browser), \
                patch.object(connect,'_json_request',return_value=response) as exchange, \
                patch.object(connect,'_validate_id_token',return_value={'sub':'new-sub','email':'owner@example.test'}) as validate:
            result=connect.sign_in()
        for thread in threads:thread.join(3)
        self.assertEqual(captured['callback_status'],200)
        self.assertEqual(captured['client_id'],['dynamic_agent_client'])
        self.assertEqual(captured['agent_name_hint'],['Lumi Connect'])
        self.assertEqual(exchange.call_args.kwargs['data']['redirect_uri'],captured['redirect_uri'][0])
        self.assertEqual(exchange.call_args.kwargs['data']['client_id'],'new-client')
        self.assertEqual(validate.call_args.args[2],captured['nonce'][0])
        self.assertEqual(len(result['accounts']),2)
        self.assertNotIn('new-a',repr(result))

    def test_cancellation_preserves_active_account(self):
        event=threading.Event();event.set()
        with patch.object(connect,'_open_sign_in',return_value=True), patch.object(connect,'_json_request') as exchange, \
                self.assertRaisesRegex(connect.ConnectError,'cancelled'):
            connect.sign_in(cancel_event=event)
        exchange.assert_not_called();self.assertEqual(connect.status()['active_account'],'account-a')


if __name__ == '__main__':unittest.main()
