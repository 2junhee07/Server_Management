package install

// Fixed remote scripts. Values (key line, binary, sudo password) go on stdin, never into these strings.
const (
	agentPath = "/usr/local/bin/server-hub-agent"

	checkScript = `uname -m; command -v systemctl >/dev/null && echo systemd=yes || echo systemd=no; id -u`

	uploadScript = `t=$(mktemp) && cat > "$t" && chmod 755 "$t" && mv "$t" /usr/local/bin/server-hub-agent`

	// stdin first line = key
	addKeyScript = `IFS= read -r K && umask 077 && mkdir -p /root/.ssh && touch /root/.ssh/authorized_keys && chmod 700 /root/.ssh && chmod 600 /root/.ssh/authorized_keys && (grep -qxF "$K" /root/.ssh/authorized_keys || printf '%s\n' "$K" >> /root/.ssh/authorized_keys)`

	// stdin first line = key
	removeKeyScript = `IFS= read -r K && f=/root/.ssh/authorized_keys && [ -f "$f" ] && t=$(mktemp) && { grep -vxF "$K" "$f" > "$t"; cat "$t" > "$f"; rm -f "$t"; }`

	removeAgentScript = `rm -f /usr/local/bin/server-hub-agent`
)

// Privilege wraps: the script follows, shell-quoted.
const (
	asRoot     = "sh -c "
	sudoNopass = "sudo -n sh -c "
	sudoPass   = "sudo -k -S -p '' sh -c " // stdin starts with "password\n"
)
