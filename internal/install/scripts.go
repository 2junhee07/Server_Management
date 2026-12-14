package install

const (
	agentPath = "/usr/local/bin/server-hub-agent"

	checkScript = `uname -m; command -v systemctl >/dev/null && echo systemd=yes || echo systemd=no; id -u; [ -e /usr/local/bin/server-hub-agent ] && echo agent=yes || echo agent=no`

	uploadScript = `t=$(mktemp /usr/local/bin/.server-hub-agent.XXXXXX) && cat > "$t" && [ "$(wc -c < "$t")" -eq %d ] && chmod 755 "$t" && mv "$t" /usr/local/bin/server-hub-agent || { rm -f "$t"; exit 1; }`

	addKeyScript = `IFS= read -r K && umask 077 && mkdir -p /root/.ssh && touch /root/.ssh/authorized_keys && chmod 700 /root/.ssh && chmod 600 /root/.ssh/authorized_keys && f=/root/.ssh/authorized_keys && (grep -qxF "$K" "$f" || { [ ! -s "$f" ] || [ -z "$(tail -c1 "$f")" ] || echo >> "$f"; printf '%s\n' "$K" >> "$f" && echo added; })`

	removeKeyScript = `IFS= read -r K && f=/root/.ssh/authorized_keys && if [ -f "$f" ]; then t=$(mktemp /root/.ssh/.authorized_keys.XXXXXX) && { grep -vxF "$K" "$f" > "$t"; rc=$?; if [ $rc -le 1 ]; then mv -f "$t" "$f"; else rm -f "$t"; false; fi; }; fi`

	removeAgentScript = `rm -f /usr/local/bin/server-hub-agent`
)

const (
	asRoot     = "sh -c "
	sudoNopass = "sudo -n sh -c "
	sudoPass   = "sudo -k -S -p '' sh -c "
)
