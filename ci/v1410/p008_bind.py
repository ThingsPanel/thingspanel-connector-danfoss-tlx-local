#!/usr/bin/env python3
from lab_api import *
import hashlib
admin,tenant=init()
installation=next(e['installation'] for e in api('GET','/api/v1/plugin/catalog',admin) if e['id']=='danfoss-tlx-local')
assert installation['state']=='enabled'
plugin=api('GET','/api/v1/service/plugin/info',tenant,query={'service_identifier':'danfoss-tlx-local'})
pid=plugin['id']
form=api('GET','/api/v1/service/access/voucher/form',tenant,query={'service_plugin_id':pid})
assert 'node' in json.dumps(form)
state={}
for task,mode,node,nodebyte,phases,expected,recovery in [
 ('AGG','aggregate','c-6-b1',0xb1,False,{'power_w':900,'energy_kwh':123.456},{'power_w':0,'energy_kwh':123.7}),
 ('PHASE','phase_sum','c-6-b2',0xb2,True,{'power_w':600,'energy_kwh':234.567,'power_l1_w':100,'power_l2_w':200,'power_l3_w':300,'voltage_l1_v':230,'voltage_l2_v':231,'voltage_l3_v':229.5,'current_l1_a':1,'current_l2_a':1.5,'current_l3_a':0},{'power_w':0,'energy_kwh':234.7,'power_l1_w':0,'power_l2_w':0,'power_l3_w':0,'voltage_l1_v':230,'voltage_l2_v':231,'voltage_l3_v':229.5,'current_l1_a':0,'current_l2_a':0,'current_l3_a':0})]:
    number='tlx-'+hashlib.sha256(b'172.31.219.240:4196\x00'+bytes([0xc6,nodebyte])).hexdigest()[:32]
    name='TP819-LAB-P008-'+task
    cfg={'host':'172.31.219.240','port':4196,'node':node,'power_mode':mode,'include_energy':True,'include_phase_values':phases,'interval_seconds':5,'timeout_seconds':10}
    voucher=json.dumps(cfg)
    aid=api('POST','/api/v1/service/access',tenant,{'name':name,'service_plugin_id':pid,'voucher':voucher})['id']
    records=api('GET','/api/v1/service/access/device/list',tenant,query={'voucher':voucher,'page':1,'page_size':10})['list']
    assert len(records)==1
    d=records[0];pc=json.loads(d['protocol_config'])
    assert d['device_number']==number==pc['device_number'] and pc['remote_id']==number and not d.get('is_bind',False)
    template=api('POST','/api/v1/device/template',tenant,{'name':name,'description':'synthetic read-only Danfoss TLX test'})
    if isinstance(template,dict) and template.get('id'):
        tid=template['id']
    else:
        hits=[x for x in api('GET','/api/v1/device/template',tenant,query={'name':name,'page':1,'page_size':10})['list'] if x.get('name')==name]
        assert len(hits)==1
        tid=hits[0]['id']
    for k in expected:
        unit='kWh' if k.endswith('_kwh') else 'W' if k.endswith('_w') else 'V' if k.endswith('_v') else 'A'
        api('POST','/api/v1/device/model/telemetry',tenant,{'data_identifier':k,'data_name':k,'unit':unit,'data_type':'Number','read_write_flag':'R','description':'Synthetic fixture field','device_template_id':tid})
    cid=api('POST','/api/v1/device_config',tenant,{'name':name+'-config','device_type':'1','protocol_type':'MQTT','device_conn_type':'B','device_template_id':tid})['id']
    result=api('POST','/api/v1/device/service/access/batch',tenant,{'service_access_id':aid,'device_list':[{'device_name':name,'device_number':number,'device_config_id':cid,'protocol_config':d['protocol_config']}]})
    if isinstance(result,list) and len(result)==1:
        bound=result[0]
    else:
        hits=[r for r in api('GET','/api/v1/device/list',tenant,query={'name':name,'page':1,'page_size':10})['list'] if r.get('name')==name]
        assert len(hits)==1
        bound=hits[0]
    state[task]={'device_id':bound['id'],'device_number':number,'voucher':voucher,'expected':expected,'recovery':recovery}
    save_private('p008-bound-ids.json',state)
assert state['AGG']['device_id']!=state['PHASE']['device_id']
print('BIND COMPLETE')
