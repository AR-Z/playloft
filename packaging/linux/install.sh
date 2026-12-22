#!/bin/sh
# Desktop:  sh install.sh
# VPS:      sudo sh install.sh --server
set -eu
cd "$(dirname "$0")"

need_ffmpeg() {
  command -v ffmpeg >/dev/null 2>&1 && return
  echo
  echo "Install ffmpeg so that every format plays, then start Playloft again. For example:"
  echo "  sudo apt install ffmpeg      (Debian, Ubuntu, Raspberry Pi)"
  echo "  sudo dnf install ffmpeg-free (Fedora)"
  echo "  sudo pacman -S ffmpeg        (Arch)"
}

if [ "${1:-}" = "--server" ]; then
  [ "$(id -u)" = 0 ] || { echo "Run this with sudo."; exit 1; }
  install -m 755 playloft /usr/local/bin/playloft
  id playloft >/dev/null 2>&1 || useradd --system --home-dir /var/lib/playloft --shell /usr/sbin/nologin playloft
  install -d -o playloft -g playloft -m 700 /var/lib/playloft
  cat > /etc/systemd/system/playloft.service <<'UNIT'
[Unit]
Description=Playloft media host
After=network-online.target
Wants=network-online.target

[Service]
User=playloft
ExecStart=/usr/local/bin/playloft -headless -data /var/lib/playloft
Restart=on-failure
NoNewPrivileges=true
ProtectSystem=strict
ProtectHome=read-only
ReadWritePaths=/var/lib/playloft
PrivateTmp=true

[Install]
WantedBy=multi-user.target
UNIT
  systemctl daemon-reload
  systemctl enable playloft
  systemctl restart playloft
  echo "Playloft is running. Get the one-time setup link with:"
  echo "  sudo journalctl -u playloft -n 20 --no-pager"
  echo "The 'playloft' user must be able to read the folders you host."
  need_ffmpeg
  exit 0
fi

bin="$HOME/.local/bin"
apps="$HOME/.local/share/applications"
icons="$HOME/.local/share/icons"
mkdir -p "$bin" "$apps" "$icons"
install -m 755 playloft "$bin/playloft"
install -m 644 playloft.png "$icons/playloft.png"
cat > "$apps/playloft.desktop" <<DESKTOP
[Desktop Entry]
Type=Application
Name=Playloft
Comment=Host your videos and music
Exec="$bin/playloft"
Icon=$icons/playloft.png
Categories=AudioVideo;
DESKTOP
echo "Installed. Open Playloft from your app menu, or run $bin/playloft"
need_ffmpeg
