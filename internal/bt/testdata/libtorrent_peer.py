# A peer made with libtorrent (the engine of qBittorrent and Deluge), for
# TestLibtorrent: everything it is told is in one JSON argument. It prints a
# line of JSON at each change of its state.
#
# Needs the Python module of libtorrent (python3-libtorrent on Debian).
import json, re, sys, time
import libtorrent as lt

o = json.loads(sys.argv[1])
settings = {
    'listen_interfaces': '127.0.0.1:%d' % o['port'], 'enable_upnp': False, 'enable_natpmp': False, 'enable_lsd': False,
    'enable_dht': o.get('dht', False), 'dht_bootstrap_nodes': o.get('bootstrap', ''), 'allow_multiple_connections_per_ip': True,
    'dht_restrict_routing_ips': False, 'dht_restrict_search_ips': False, 'dht_ignore_dark_internet': False,
    'dht_enforce_node_id': False, 'dht_prefer_verified_node_ids': False, 'min_reconnect_time': 1,
    'alert_mask': lt.alert.category_t.error_notification | lt.alert.category_t.peer_notification | (lt.alert.category_t.peer_log_notification if o.get('fast') else 0),
}
# peer connections: transport and encryption
for key in ('enable_incoming_utp', 'enable_outgoing_utp', 'enable_incoming_tcp', 'enable_outgoing_tcp', 'in_enc_policy', 'out_enc_policy', 'allowed_enc_level', 'prefer_rc4'):
    if key in o:
        settings[key] = o[key]
ses = lt.session(settings)
if o.get('torrent'):
    p = lt.add_torrent_params()
    p.ti = lt.torrent_info(o['torrent'])
else:
    p = lt.parse_magnet_uri(o['magnet'])
p.save_path = o['dir']
if not o.get('pex', True):
    p.flags |= lt.torrent_flags.disable_pex
h = ses.add_torrent(p)
if o.get('limit'):
    h.set_download_limit(o['limit'])  # the one of the session leaves out the local network
for host, port in o.get('peers', []):
    h.connect_peer((host, port))
last, told = None, 0
fast = {}  # messages of the Fast Extension, sent and received: the pieces they name
while True:
    s = h.status()
    # it announces every 15 minutes by itself: not waited for
    if o.get('dht') and s.num_peers == 0 and time.time() - told > 2:
        told = time.time()
        h.force_dht_announce()
    kinds = sorted({('utp' if x.flags & 1 << 17 else 'tcp') + ('+rc4' if x.flags & lt.peer_info.rc4_encrypted else '') for x in h.get_peer_info()})
    now = {'state': str(s.state), 'progress': round(s.progress, 3), 'peers': s.num_peers, 'nodes': ses.status().dht_nodes, 'seeding': bool(s.is_seeding), 'kinds': kinds, 'fast': {k: list(v) for k, v in fast.items()}}
    if now != last:
        print(json.dumps(now), flush=True)
        last = now
    for a in ses.pop_alerts():
        if isinstance(a, lt.peer_log_alert):
            m = re.search(r'(<==|==>) (HAVE_ALL|HAVE_NONE|ALLOWED_FAST|REJECT_PIECE|SUGGEST_PIECE) \[ *(?:piece: *)?(\w*)', a.message())
            if m:
                fast.setdefault(('received ' if m[1] == '<==' else 'sent ') + m[2], []).append(int(m[3] or 0))
            continue
        print('#', a.message(), file=sys.stderr, flush=True)
    for host, port in o.get('peers', []):
        if s.num_peers == 0:
            h.connect_peer((host, port))
    time.sleep(.2)
