# 1. Check current launcher

cat ~/.c-switch/current/google-chrome

# 2. Replace it with a guaranteed working one

cat << 'EOF' > ~/.c-switch/current/google-chrome
#!/bin/sh

# c-switch launcher - Sandbox fix for old Chrome on Ubuntu

exec "/home/kushal/.c-switch/versions/120.0.6046.0/chrome-linux64/chrome" \
 --user-data-dir="$HOME/.c-switch/profiles/120.0.6046.0" \
  --no-first-run \
  --disable-update \
  --disable-sync \
  --disable-setuid-sandbox \
  --no-sandbox \
  "$@"
EOF

chmod +x ~/.c-switch/current/google-chrome
