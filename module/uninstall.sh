#!/system/bin/sh
MODDIR=${0%/*}
"$MODDIR/bin/zako-ctl" stop >/dev/null 2>&1
# User data/config lives outside the module directory and is intentionally kept.
exit 0
