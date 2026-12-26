# Shared by the isolated browser-upgrade and prior-release tests. Ports always
# belong to temporary containers created in the calling script.
fcp_test_pg_pid=
stop_test_pg_forward() {
 if [[ -n "$fcp_test_pg_pid" ]];then
   kill "$fcp_test_pg_pid" 2>/dev/null || :
   wait "$fcp_test_pg_pid" || :
   fcp_test_pg_pid=
 fi
}

wait_for_test_pg() {
 local profile=${FCP_TEST_COLIMA_PROFILE:-} id port cfg
 local -a ports=() fwd=()
 for id in "$@"; do
   [[ "$id" =~ ^[0-9a-f]{64}$ ]] || return 1
   port=$(docker port "$id" 5432/tcp)
   [[ "$port" =~ ^127\.0\.0\.1:[0-9]+$ ]] || return 1
   ports+=("${port##*:}")
   fwd+=(-L "$port:$port")
 done
 # Optional for a named local Colima VM with port auto-forwarding disabled.
 if [[ -n "$profile" ]];then
   [[ "$profile" =~ ^[a-zA-Z0-9_-]+$ && "$DOCKER_HOST" == "unix://$HOME/.colima/$profile/docker.sock" ]] || return 1
   cfg="$HOME/.colima/_lima/colima-$profile/ssh.config"
   test -s "$cfg"
   ssh -F "$cfg" -S none -o HostName=127.0.0.1 -o ControlMaster=no -o BatchMode=yes \
       -o ExitOnForwardFailure=yes -N "${fwd[@]}" "lima-colima-$profile" &
   fcp_test_pg_pid=$!
 fi
 # Docker may finish publishing after PostgreSQL inside the VM reports ready.
 # Verify a PostgreSQL listener on each host port before running the tests.
 python3 - "${ports[@]}" <<'PY'
import socket,sys,time
pending = set(map(int,sys.argv[1:]))
end = time.monotonic() + 30
while pending and time.monotonic() < end:
    for port in list(pending):
        try:
            with socket.create_connection(("127.0.0.1", port),timeout=1) as s:
                s.sendall(bytes.fromhex("0000000804d2162f"))  # PostgreSQL SSLRequest
                if s.recv(1) in (b"N", b"S"):
                    pending.remove(port)
        except OSError:
            pass
    if pending:
        time.sleep(.25)
if pending:
    sys.exit("Test PostgreSQL unavailable on loopback ports " + str(sorted(pending)))
PY
 if [[ -n "$fcp_test_pg_pid" ]];then kill -0 "$fcp_test_pg_pid";fi
}
