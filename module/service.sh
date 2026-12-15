#!/system/bin/sh
# KernelSU late_start service: wait for Android boot, then start ZakoAI Proxy.
MODDIR=${0%/*}
[ -f "$MODDIR/disable" ] && exit 0

if command -v getprop >/dev/null 2>&1; then
  i=0
  while [ "$(getprop sys.boot_completed 2>/dev/null)" != "1" ] && [ "$i" -lt 90 ]; do
    sleep 1
    i=$((i + 1))
  done
fi

"$MODDIR/bin/zako-ctl" start --boot >/dev/null 2>&1
exit 0
