#!/usr/bin/env bash
# DeskPulse one-line installer for Linux desktops (with first-class KDE Plasma 6 support)
# Usage:
#   curl -fsSL https://raw.githubusercontent.com/gonwe/deskpulse/main/install.sh | bash
#   curl -fsSL https://raw.githubusercontent.com/gonwe/deskpulse/main/install.sh | bash -s -- --uninstall
# Options:
#   --local        Build & install from current git checkout instead of GitHub Release
#   --skip-deps    Do not invoke system package manager to install missing runtime deps
#   --install-apk  Automatically install DeskPulse APK if an ADB device is connected
#   --uninstall    Remove DeskPulse binary, systemd service, desktop entry & KDE Plasmoid
set -euo pipefail

REPO="${DESKPULSE_REPO:-gonwe/deskpulse}"
BRANCH="${DESKPULSE_BRANCH:-main}"
BIN_DIR="${HOME}/.local/bin"
UNIT_DIR="${HOME}/.config/systemd/user"
APP_DIR="${HOME}/.local/share/applications"
DATA_DIR="${HOME}/.local/share/deskpulse"

LOCAL_MODE=0
SKIP_DEPS="${DESKPULSE_SKIP_DEPS:-0}"
INSTALL_APK="${DESKPULSE_INSTALL_APK:-0}"
UNINSTALL_MODE=0

for arg in "$@"; do
  case "$arg" in
    --local) LOCAL_MODE=1 ;;
    --skip-deps) SKIP_DEPS=1 ;;
    --install-apk) INSTALL_APK=1 ;;
    --uninstall) UNINSTALL_MODE=1 ;;
    -h|--help)
      sed -n '2,12p' "$0"
      exit 0
      ;;
    *)
      echo "Unknown option: $arg" >&2
      exit 2
      ;;
  esac
done

# --- Pretty logging ---
if [ -t 1 ]; then
  C_INFO='\033[1;36m'
  C_OK='\033[1;32m'
  C_WARN='\033[1;33m'
  C_ERR='\033[1;31m'
  C_RST='\033[0m'
else
  C_INFO='' C_OK='' C_WARN='' C_ERR='' C_RST=''
fi
info() { printf "${C_INFO}==>${C_RST} %s\n" "$*"; }
ok()   { printf "${C_OK} ✓ ${C_RST} %s\n" "$*"; }
warn() { printf "${C_WARN} ! ${C_RST} %s\n" "$*"; }
err()  { printf "${C_ERR} ✗ ${C_RST} %s\n" "$*" >&2; }

do_uninstall() {
  info "正在卸载 DeskPulse..."
  systemctl --user disable --now deskpulse.service 2>/dev/null || true
  rm -f "${UNIT_DIR}/deskpulse.service"
  systemctl --user daemon-reload 2>/dev/null || true
  rm -f "${BIN_DIR}/deskpulse" "${APP_DIR}/deskpulse.desktop"
  rm -rf "${DATA_DIR}"
  if command -v kpackagetool6 >/dev/null 2>&1; then
    kpackagetool6 --type Plasma/Applet --remove io.github.deskpulse.plasmoid 2>/dev/null || true
  fi
  if command -v kbuildsycoca6 >/dev/null 2>&1; then
    kbuildsycoca6 --noincremental >/dev/null 2>&1 || true
  fi
  ok "DeskPulse 已卸载（用户配置保留在 ~/.config/deskpulse，如需彻底删除可手动移除）。"
}

if [ "$UNINSTALL_MODE" -eq 1 ]; then
  do_uninstall
  exit 0
fi

# --- OS / Arch / KDE detection ---
if [ "$(uname -s)" != "Linux" ]; then
  err "DeskPulse 服务端目前仅支持 Linux。"
  exit 1
fi

ARCH_RAW="$(uname -m)"
case "$ARCH_RAW" in
  x86_64|amd64) ARCH="amd64" ;;
  aarch64|arm64) ARCH="arm64" ;;
  *)
    err "不支持的 CPU 架构: $ARCH_RAW（仅支持 x86_64 / arm64）"
    exit 1
    ;;
esac

DISTRO_ID="unknown"
DISTRO_LIKE=""
DISTRO_NAME="Linux"
if [ -r /etc/os-release ]; then
  # shellcheck disable=SC1091
  . /etc/os-release
  DISTRO_ID="${ID:-unknown}"
  DISTRO_LIKE="${ID_LIKE:-}"
  DISTRO_NAME="${PRETTY_NAME:-$DISTRO_ID}"
fi

KDE_VER=0
if command -v kpackagetool6 >/dev/null 2>&1; then
  KDE_VER=6
elif command -v kpackagetool5 >/dev/null 2>&1; then
  KDE_VER=5
fi

info "检测到系统: ${DISTRO_NAME} (${ARCH})$([ "$KDE_VER" -gt 0 ] && printf ' · KDE Plasma %d' "$KDE_VER")"

# --- Install missing runtime dependencies ---
install_runtime_deps() {
  if [ "$SKIP_DEPS" = "1" ]; then
    return 0
  fi

  local need_adb=0 need_pw=0 need_curl=0 need_unzip=0
  command -v adb >/dev/null 2>&1 || need_adb=1
  command -v pw-cat >/dev/null 2>&1 || need_pw=1
  command -v curl >/dev/null 2>&1 || need_curl=1
  command -v unzip >/dev/null 2>&1 || need_unzip=1

  if [ $((need_adb + need_pw + need_curl + need_unzip)) -eq 0 ]; then
    ok "基础运行依赖已齐全 (adb, pw-cat, curl, unzip)"
    return 0
  fi

  info "检测到缺少部分运行依赖，准备自动安装..."
  local sudo_cmd=""
  if [ "$(id -u)" -ne 0 ]; then
    if command -v sudo >/dev/null 2>&1; then
      sudo_cmd="sudo"
    else
      warn "未找到 sudo，跳过系统包安装，请手动安装 adb、pipewire (pw-cat) 与 unzip。"
      return 0
    fi
  fi

  case "$DISTRO_ID" in
    arch|cachyos|manjaro|endeavouros|garuda)
      local pkgs=()
      [ "$need_adb" -eq 1 ] && pkgs+=(android-tools)
      [ "$need_pw" -eq 1 ] && pkgs+=(pipewire)
      [ "$need_curl" -eq 1 ] && pkgs+=(curl)
      [ "$need_unzip" -eq 1 ] && pkgs+=(unzip)
      $sudo_cmd pacman -Sy --needed --noconfirm "${pkgs[@]}"
      ;;
    ubuntu|debian|deepin|uos|linuxmint|pop|kali)
      local pkgs=()
      [ "$need_adb" -eq 1 ] && pkgs+=(adb)
      [ "$need_pw" -eq 1 ] && pkgs+=(pipewire-bin)
      [ "$need_curl" -eq 1 ] && pkgs+=(curl)
      [ "$need_unzip" -eq 1 ] && pkgs+=(unzip)
      $sudo_cmd apt-get update -qq
      $sudo_cmd apt-get install -y -qq "${pkgs[@]}" || true
      ;;
    fedora|nobara|rhel|centos|rocky|almalinux)
      local pkgs=()
      [ "$need_adb" -eq 1 ] && pkgs+=(android-tools)
      [ "$need_pw" -eq 1 ] && pkgs+=(pipewire-utils)
      [ "$need_curl" -eq 1 ] && pkgs+=(curl)
      [ "$need_unzip" -eq 1 ] && pkgs+=(unzip)
      $sudo_cmd dnf install -y -q "${pkgs[@]}"
      ;;
    opensuse*|suse|sles)
      local pkgs=()
      [ "$need_adb" -eq 1 ] && pkgs+=(android-tools)
      [ "$need_pw" -eq 1 ] && pkgs+=(pipewire-tools)
      [ "$need_curl" -eq 1 ] && pkgs+=(curl)
      [ "$need_unzip" -eq 1 ] && pkgs+=(unzip)
      $sudo_cmd zypper --non-interactive install "${pkgs[@]}"
      ;;
    *)
      case "$DISTRO_LIKE" in
        *arch*)
          $sudo_cmd pacman -Sy --needed --noconfirm android-tools pipewire curl unzip ;;
        *debian*|*ubuntu*)
          $sudo_cmd apt-get update -qq && $sudo_cmd apt-get install -y -qq adb pipewire-bin curl unzip ;;
        *fedora*|*rhel*)
          $sudo_cmd dnf install -y -q android-tools pipewire-utils curl unzip ;;
        *suse*)
          $sudo_cmd zypper --non-interactive install android-tools pipewire-tools curl unzip ;;
        *)
          warn "未识别的发行版 (${DISTRO_ID})，请手动确保已安装 adb、pipewire (pw-cat) 与 unzip。" ;;
      esac
      ;;
  esac
}

install_runtime_deps

# --- Locate local checkout if run inside repo ---
LOCAL_ROOT=""
if [ -n "${BASH_SOURCE[0]:-}" ] && [ -f "${BASH_SOURCE[0]}" ]; then
  CANDIDATE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
  if [ -f "${CANDIDATE}/daemon/go.mod" ] && [ -d "${CANDIDATE}/kde-plasmoid" ]; then
    LOCAL_ROOT="$CANDIDATE"
    LOCAL_MODE=1
  fi
fi

TMP_DIR="$(mktemp -d /tmp/deskpulse-install-XXXXXX)"
trap 'rm -rf "$TMP_DIR"' EXIT

mkdir -p "$BIN_DIR" "$UNIT_DIR" "$APP_DIR" "$DATA_DIR"

INSTALLED_BIN=0
PLASMOID_SRC=""
APK_PATH=""
SERVICE_SRC=""
DESKTOP_SRC=""
VCAM_SCRIPT_SRC=""

# --- Method 1: Local source checkout ---
if [ "$LOCAL_MODE" -eq 1 ] && [ -n "$LOCAL_ROOT" ]; then
  info "使用本地源码目录编译安装: ${LOCAL_ROOT}"
  if ! command -v go >/dev/null 2>&1; then
    err "本地编译需要安装 Go (>= 1.24)。"
    exit 1
  fi
  (cd "${LOCAL_ROOT}/daemon" && go build -o "${TMP_DIR}/deskpulse" ./cmd/deskpulse)
  install -m 0755 "${TMP_DIR}/deskpulse" "${BIN_DIR}/deskpulse"
  INSTALLED_BIN=1
  PLASMOID_SRC="${LOCAL_ROOT}/kde-plasmoid"
  SERVICE_SRC="${LOCAL_ROOT}/scripts/deskpulse.service"
  DESKTOP_SRC="${LOCAL_ROOT}/scripts/deskpulse.desktop"
  VCAM_SCRIPT_SRC="${LOCAL_ROOT}/scripts/setup-vcam.sh"
  if [ -f "${LOCAL_ROOT}/android/app/build/sdk-out/deskpulse-debug.apk" ]; then
    APK_PATH="${LOCAL_ROOT}/android/app/build/sdk-out/deskpulse-debug.apk"
  fi
fi

# --- Method 2: Download prebuilt GitHub Release ---
if [ "$INSTALLED_BIN" -eq 0 ]; then
  RELEASE_API="https://api.github.com/repos/${REPO}/releases/latest"
  info "查询最新 GitHub Release (${REPO})..."
  REL_JSON="$(curl -fsSL --max-time 10 "$RELEASE_API" 2>/dev/null || true)"
  if [ -n "$REL_JSON" ] && printf '%s' "$REL_JSON" | grep -q "deskpulse-linux-${ARCH}"; then
    BIN_URL="$(printf '%s' "$REL_JSON" | grep -oE "https://[^\"]+/deskpulse-linux-${ARCH}" | head -n 1 || true)"
    PLASMOID_URL="$(printf '%s' "$REL_JSON" | grep -oE 'https://[^"]+/deskpulse\.plasmoid' | head -n 1 || true)"
    APK_URL="$(printf '%s' "$REL_JSON" | grep -oE 'https://[^"]+/deskpulse[^"]*\.apk' | head -n 1 || true)"

    if [ -n "$BIN_URL" ]; then
      info "下载预编译二进制: deskpulse-linux-${ARCH}..."
      curl -fsSL --max-time 60 "$BIN_URL" -o "${TMP_DIR}/deskpulse"
      install -m 0755 "${TMP_DIR}/deskpulse" "${BIN_DIR}/deskpulse"
      INSTALLED_BIN=1
    fi
    if [ -n "$PLASMOID_URL" ]; then
      curl -fsSL --max-time 30 "$PLASMOID_URL" -o "${TMP_DIR}/deskpulse.plasmoid" || true
      if [ -s "${TMP_DIR}/deskpulse.plasmoid" ]; then
        PLASMOID_SRC="${TMP_DIR}/deskpulse.plasmoid"
      fi
    fi
    if [ -n "$APK_URL" ]; then
      if curl -fsSL --max-time 60 "$APK_URL" -o "${DATA_DIR}/deskpulse.apk" 2>/dev/null; then
        APK_PATH="${DATA_DIR}/deskpulse.apk"
      fi
    fi
  fi
fi

# --- Method 3: Fallback to GitHub source tarball + Go build ---
if [ "$INSTALLED_BIN" -eq 0 ]; then
  info "未检测到预编译 Release，尝试从源码分支 (${BRANCH}) 编译安装..."
  if ! command -v go >/dev/null 2>&1; then
    err "未找到预编译 Release 且本机未安装 Go (>= 1.24)。请先安装 Go 或等待仓库发布 Release。"
    exit 1
  fi
  TAR_URL="https://github.com/${REPO}/archive/refs/heads/${BRANCH}.tar.gz"
  curl -fsSL --max-time 60 "$TAR_URL" | tar -xz -C "$TMP_DIR"
  SRC_DIR="$(find "$TMP_DIR" -mindepth 1 -maxdepth 1 -type d | head -n 1)"
  if [ -z "$SRC_DIR" ] || [ ! -f "${SRC_DIR}/daemon/go.mod" ]; then
    err "源码下载失败（如果仓库仍为私有，请在本地克隆目录中运行 ./install.sh --local）。"
    exit 1
  fi
  (cd "${SRC_DIR}/daemon" && go build -o "${TMP_DIR}/deskpulse" ./cmd/deskpulse)
  install -m 0755 "${TMP_DIR}/deskpulse" "${BIN_DIR}/deskpulse"
  INSTALLED_BIN=1
  PLASMOID_SRC="${SRC_DIR}/kde-plasmoid"
  SERVICE_SRC="${SRC_DIR}/scripts/deskpulse.service"
  DESKTOP_SRC="${SRC_DIR}/scripts/deskpulse.desktop"
  VCAM_SCRIPT_SRC="${SRC_DIR}/scripts/setup-vcam.sh"
fi

ok "服务端二进制已安装到 ${BIN_DIR}/deskpulse"

# --- Install systemd user unit ---
if [ -n "$SERVICE_SRC" ] && [ -f "$SERVICE_SRC" ]; then
  cp "$SERVICE_SRC" "${UNIT_DIR}/deskpulse.service"
else
  cat > "${UNIT_DIR}/deskpulse.service" <<'EOF'
[Unit]
Description=DeskPulse Android Telemetry Dashboard & Virtual Audio Daemon
PartOf=graphical-session.target
After=graphical-session.target pipewire.service

[Service]
ExecStart=%h/.local/bin/deskpulse serve
Restart=on-failure
RestartSec=4
KillMode=process
TimeoutStopSec=10

[Install]
WantedBy=graphical-session.target
EOF
fi

# --- Install desktop launcher entry ---
if [ -n "$DESKTOP_SRC" ] && [ -f "$DESKTOP_SRC" ]; then
  sed "s|%h|${HOME}|g" "$DESKTOP_SRC" > "${APP_DIR}/deskpulse.desktop"
else
  cat > "${APP_DIR}/deskpulse.desktop" <<EOF
[Desktop Entry]
Type=Application
Name=DeskPulse
GenericName=Android Desktop Telemetry & Audio Panel
Comment=Open DeskPulse settings and status panel (starts background service if needed)
Exec=${BIN_DIR}/deskpulse settings
Icon=phone
Terminal=false
StartupNotify=false
Categories=Utility;System;Monitor;
Keywords=DeskPulse;Android;ADB;Dashboard;仪表盘;手机副屏;
EOF
fi

if [ -n "$VCAM_SCRIPT_SRC" ] && [ -f "$VCAM_SCRIPT_SRC" ]; then
  install -m 0755 "$VCAM_SCRIPT_SRC" "${DATA_DIR}/setup-vcam.sh"
fi

# Refresh application launcher cache
if command -v update-desktop-database >/dev/null 2>&1; then
  update-desktop-database "$APP_DIR" >/dev/null 2>&1 || true
fi

# --- KDE Plasma 6 integration ---
if [ "$KDE_VER" -eq 6 ]; then
  if [ -n "$PLASMOID_SRC" ] && [ -e "$PLASMOID_SRC" ]; then
    info "检测到 KDE Plasma 6，正在安装/升级 DeskPulse 面板部件..."
    if kpackagetool6 --type Plasma/Applet --show io.github.deskpulse.plasmoid >/dev/null 2>&1; then
      kpackagetool6 --type Plasma/Applet --upgrade "$PLASMOID_SRC" >/dev/null
      ok "KDE Plasma 6 部件 io.github.deskpulse.plasmoid 已升级"
    else
      kpackagetool6 --type Plasma/Applet --install "$PLASMOID_SRC" >/dev/null
      ok "KDE Plasma 6 部件 io.github.deskpulse.plasmoid 已安装"
    fi
  else
    warn "未获取到 KDE 部件包，仅安装系统托盘与 Web 设置面板（两者均原生兼容 Plasma 6）。"
  fi
  if command -v kbuildsycoca6 >/dev/null 2>&1; then
    kbuildsycoca6 --noincremental >/dev/null 2>&1 || true
  fi
elif [ "$KDE_VER" -eq 5 ]; then
  warn "检测到 KDE Plasma 5：Plasma 面板部件仅支持 Plasma 6，但系统托盘与 Web 设置弹窗可完整运行。"
fi

# --- Enable & start systemd user service ---
if command -v systemctl >/dev/null 2>&1 && systemctl --user status >/dev/null 2>&1; then
  info "启用并启动 systemd 用户服务 deskpulse.service..."
  systemctl --user daemon-reload
  systemctl --user enable deskpulse.service >/dev/null 2>&1 || true
  systemctl --user restart deskpulse.service
  ok "deskpulse.service 已启动并设为开机自启"
else
  warn "未检测到活跃的 systemd --user 会话，请手动运行: ${BIN_DIR}/deskpulse serve"
fi

# --- Optional APK install ---
if [ -n "$APK_PATH" ] && [ -f "$APK_PATH" ]; then
  if [ "$INSTALL_APK" = "1" ] && command -v adb >/dev/null 2>&1; then
    if adb devices | awk 'NR>1 && $2=="device"{found=1} END{exit !found}'; then
      info "检测到已连接的 Android 设备，正在安装 APK..."
      adb install -r "$APK_PATH" && ok "Android 客户端已安装到手机"
    fi
  fi
fi

# --- PATH check ---
case ":${PATH}:" in
  *":${BIN_DIR}:"*) ;;
  *)
    warn "${BIN_DIR} 尚未加入当前 PATH，请将 export PATH=\"\$HOME/.local/bin:\$PATH\" 添加到 ~/.bashrc 或 ~/.zshrc。"
    ;;
esac

echo ""
printf "${C_OK}DeskPulse 安装完成！${C_RST}\n"
echo "  • 系统托盘：右下角托盘已出现 DeskPulse 图标（左键打开设置与手机预览，右键切皮肤/字体/退出）"
if [ "$KDE_VER" -eq 6 ]; then
  echo "  • KDE Plasma 6 部件：右键桌面面板 → 添加或管理部件 → 搜索「DeskPulse」即可拖入面板"
fi
echo "  • 常用命令：deskpulse settings | deskpulse status | deskpulse launch | deskpulse preset industrial"
if [ -n "$APK_PATH" ] && [ -f "$APK_PATH" ]; then
  echo "  • 安装手机客户端：adb install -r \"${APK_PATH}\""
fi
if [ -f "${DATA_DIR}/setup-vcam.sh" ]; then
  echo "  • 启用系统虚拟摄像头（可选）：${DATA_DIR}/setup-vcam.sh"
fi
