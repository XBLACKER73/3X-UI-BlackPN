package overtunnel

// metricsProbeScript is streamed to the Iran server over key-only SSH. Every
// section is framed with @@ markers so partial failures never corrupt parsing.
const metricsProbeScript = `LANG=C; export LANG
echo __OVM_BEGIN__
echo @@HOSTSTAT
sed -n '/^cpu /p' /proc/stat 2>/dev/null
echo @@HOSTLOAD
cat /proc/loadavg 2>/dev/null
echo @@HOSTUPTIME
cat /proc/uptime 2>/dev/null
echo @@HOSTMEM
cat /proc/meminfo 2>/dev/null
echo @@HOSTDEV
cat /proc/net/dev 2>/dev/null
echo @@HOSTROUTE
cat /proc/net/route 2>/dev/null
echo @@HOSTDF
df -Pk / 2>/dev/null | awk 'NR==2 {print $2, $4}'
echo @@CORES
nproc 2>/dev/null || echo 1
units=""
pairs=""
for dir in /etc/overtun /etc/overtun/tunnels/t*; do
  [ -f "$dir/tunnel.env" ] && [ -f "$dir/frp.toml" ] || continue
  if [ "$dir" = /etc/overtun ]; then
    id=main; svc=overtun; raw=overtun-raw
  else
    id=${dir##*/}
    svc=overtun-$id; raw=overtun-raw-$id
  fi
  role=$(sed -n 's/^ROLE=//p' "$dir/tunnel.env" 2>/dev/null | head -n 1 | tr -d "\"'")
  [ "$role" = iran ] || continue
  rawf=0
  [ -f "/etc/systemd/system/$raw.service" ] && rawf=1
  if [ "$id" = main ]; then
    size=$(find "$dir" -maxdepth 1 -type f -exec wc -c {} + 2>/dev/null | tail -n 1 | awk '{print $1}')
  else
    size=$(find "$dir" -type f -exec wc -c {} + 2>/dev/null | tail -n 1 | awk '{print $1}')
  fi
  case "$size" in ''|*[!0-9]*) size=0 ;; esac
  printf '@@TUNNEL\t%s\t%s\t%s\n' "$id" "$size" "$rawf"
  cat "$dir/tunnel.env" 2>/dev/null
  printf '\n'
  units="$units $svc.service"
  rawsvc=$(sed -n 's/^RAWSVC=//p' "$dir/tunnel.env" 2>/dev/null | head -n 1 | tr -d "\"'")
  trans=$(sed -n 's/^TRANSPORT=//p' "$dir/tunnel.env" 2>/dev/null | head -n 1 | tr -d "\"'")
  [ -n "$rawsvc" ] && rawf=1
  case "$trans" in faketcp|FakeTCP) rawf=1 ;; esac
  if [ "$rawf" = 1 ]; then
    units="$units $raw.service"
    pairs="$pairs$svc:$raw
"
  else
    pairs="$pairs$svc:
"
  fi
done
if [ -n "$units" ]; then
  echo @@SYSTEMD
  systemctl show --property=Id,LoadState,ActiveState,SubState,MainPID,NRestarts,IPAccounting,IPIngressBytes,IPEgressBytes,CPUUsageNSec,MemoryCurrent,TasksCurrent,ExecMainStartTimestampMonotonic,ActiveEnterTimestampMonotonic $units 2>/dev/null
fi
if [ -n "$pairs" ]; then
  printf '%s' "$pairs" | while IFS=: read -r svc raw; do
    [ -n "$svc" ] || continue
    for unit in $svc $raw; do
      [ -n "$unit" ] || continue
      mpid=$(systemctl show -p MainPID --value "$unit.service" 2>/dev/null)
      case "$mpid" in ''|0|*[!0-9]*) continue ;; esac
      if [ -r "/proc/$mpid/stat" ]; then
        printf '@@PIDSTAT\t%s\n' "$mpid"
        cat "/proc/$mpid/stat"
      fi
      if [ -r "/proc/$mpid/status" ]; then
        rss=$(awk '/^VmRSS:/{print $2; exit}' "/proc/$mpid/status" 2>/dev/null)
        if [ -n "$rss" ]; then
          printf '@@PIDRSS\t%s\n%s\n' "$mpid" "$rss"
        fi
      fi
    done
  done
fi
echo @@END
echo __OVM_END__
`
