#!/system/bin/sh
# KernelSU installer customization.
ui_print() { echo "$1"; }

ARCH="$(uname -m)"
case "$ARCH" in
  aarch64|arm64) ;;
  *)
    ui_print "! ZakoAI Proxy 仅提供 arm64 二进制，当前架构: $ARCH"
    exit 1
    ;;
esac

chmod 0755 "$MODPATH/service.sh" "$MODPATH/action.sh" "$MODPATH/uninstall.sh" "$MODPATH/customize.sh" 2>/dev/null
chmod 0755 "$MODPATH/bin/zako-ctl" "$MODPATH/bin/zakoai-proxy" "$MODPATH/bin/zakoctl.sh" 2>/dev/null
chmod 0644 "$MODPATH/module.prop" 2>/dev/null
ui_print "- ZakoAI Proxy 已安装，首次打开模块 WebUI 完成端口与更新设置"
