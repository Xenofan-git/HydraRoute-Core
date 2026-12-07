"""Strict assertions for the historical recovery probe's machine-readable receipts."""
import json,sys
from pathlib import Path
rows={}
for line in Path(sys.argv[1]).read_text().splitlines():
    if line.startswith('{'):
        d=json.loads(line)
        if 'case' in d:
            assert d['case'] not in rows
            rows[d['case']]=d
assert rows['baseline']['pid']>1 and rows['baseline']['observed']
for n in (10,30,60):
    r=rows[f'external_link_{n}s']
    assert r['actual_link_down_s']>=n and r['same_pid'],r
    assert r['data_failure_s'] is not None and r['data_recovery_s'] is not None,r
    assert r['monitor_recovery_s'] is not None,r
    if n>=30:
        assert r['monitor_failure_s'] is not None and r['tracked_full_round_s'] is not None,r
        assert set(['wan_unreachable','wan_recovered','observatory_probe_queued','observatory_probe_completed']).issubset(r['event_types']),r
for name,count in [('one_peer',1),('all_peers',0)]:
    r=rows[name]
    assert r['same_pid'] and r['conditional_traffic_s'] is not None and r['observatory_s'] is not None,r
    assert r['data_recovery_s'] is not None and r['observatory_recovery_from_after_traffic_s'] is not None,r
    assert r['down_health']['healthy']==count,r
r=rows['frozen']
assert all(r[k] is not None for k in ('data_failure_s','new_pid_after_first_data_failure_s','data_recovery_from_after_restart_s')),r
assert r['watchdog_event_count']==1 and r['data_marker'] in ('peer-a-marker','peer-b-marker'),r
r=rows['steady_window']
assert r['pid_stable'] and r['configuration_same'] and r['watchdog_event_count']==1 and r['restart_count']=='0',r
print('ARM64_RECOVERY_ALL_ASSERTIONS_PASS')
