#!/usr/bin/env bash
# The caller owns cleanup of consul_pid and the private temporary directory.
start_consul() {
    local dir=$1 base
    base=$((20000 + RANDOM))
    cat >"$dir/consul.json" <<EOF
{"ports":{"server":$base,"serf_lan":$((base+1)),"serf_wan":$((base+2)),
"http":$((base+3)),"dns":-1,"grpc":-1,"grpc_tls":-1}}
EOF
    export CONSUL_HTTP_ADDR="http://127.0.0.1:$((base+3))"
    consul agent -dev -disable-host-node-id -node=backmaster-test \
        -client=127.0.0.1 -bind=127.0.0.1 -config-file="$dir/consul.json" \
        >"$dir/consul.log" 2>&1 &
    consul_pid=$!
    for _ in {1..100}; do
        kill -0 "$consul_pid" 2>/dev/null || break
        if consul operator raft list-peers 2>/dev/null | grep -qw leader; then
            return 0
        fi
        sleep 0.1
    done
    cat "$dir/consul.log" >&2
    return 1
}
