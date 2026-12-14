package install

// Fixed remote scripts. Values (key line, binary, sudo password) go on stdin, never into these strings.
const (
	agentPath = "/usr/local/bin/server-hub-agent"

	checkScript = `uname -m; command -v systemctl >/dev/null && echo systemd=yes || echo systemd=no; id -u`

	// %d = binary size in bytes (ours, not user input). Same-dir temp file so mv is an atomic rename.
	// ponytail: a cancel mid-upload can still race rollback (the remote mv may land after remove-agent); add a remote lock if that bites.
	uploadScript = `t=$(mktemp /usr/local/bin/.server-hub-agent.XXXXXX) && cat > "$t" && [ "$(wc -c < "$t")" -eq %d ] && chmod 755 "$t" && mv "$t" /usr/local/bin/server-hub-agent || { rm -f "$t"; exit 1; }`

	// stdin first line = key. Adds a newline first if the file doesn't end in one, so the admin's last key stays intact.
	addKeyScript = `IFS= read -r K && umask 077 && mkdir -p /root/.ssh && touch /root/.ssh/authorized_keys && chmod 700 /root/.ssh && chmod 600 /root/.ssh/authorized_keys && f=/root/.ssh/authorized_keys && (grep -qxF "$K" "$f" || { [ ! -s "$f" ] || [ -z "$(tail -c1 "$f")" ] || echo >> "$f"; printf '%s\n' "$K" >> "$f"; })`

	// stdin first line = key. Replaces the file by atomic rename (same-dir 0600 temp) only if grep
	// worked (exit 0/1), so a full disk can't leave it truncated; a missing file is success.
	removeKeyScript = `IFS= read -r K && f=/root/.ssh/authorized_keys && if [ -f "$f" ]; then t=$(mktemp /root/.ssh/.authorized_keys.XXXXXX) && { grep -vxF "$K" "$f" > "$t"; rc=$?; if [ $rc -le 1 ]; then mv -f "$t" "$f"; else rm -f "$t"; false; fi; }; fi`

	removeAgentScript = `rm -f /usr/local/bin/server-hub-agent`
)

// Privilege wraps: the script follows, shell-quoted.
const (
	asRoot     = "sh -c "
	sudoNopass = "sudo -n sh -c "
	sudoPass   = "sudo -k -S -p '' sh -c " // stdin starts with "password\n"
)
