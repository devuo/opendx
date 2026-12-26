# Finder may start the launcher without the login shell's Node.js path.
node_ready() {
  command -v npm >/dev/null &&
    node -e 'process.exit(Number(process.versions.node.split(".")[0]) < 20 ? 1 : 0)' 2>/dev/null
}

if ! node_ready; then
  export NVM_DIR="${NVM_DIR:-$HOME/.nvm}"
  if [[ -r "$NVM_DIR/nvm.sh" ]]; then
    # NVM uses optional shell variables. Do not select a project .nvmrc.
    set +u
    source "$NVM_DIR/nvm.sh" --no-use && nvm use --silent default || true
    set -u
  fi
fi
