# server-hub

여러 Linux 서버를 한 화면에서 모니터링하고 관리하는 웹 콘솔이에요. hub 한 대가 등록된 서버에 root SSH로 접속해 상태를 모으고, 컨테이너 제어와 웹 터미널, 텔레그램 알림을 제공해요. 웹 화면은 hub 바이너리에 들어 있어요.

## 요구 사항

- 빌드하는 컴퓨터에 Go와 make
- hub는 Debian 12 LXC (amd64)
- 관리할 서버는 systemd와 sshd가 있는 Linux (amd64 또는 arm64)

## 빌드

```bash
make hub
```

결과는 `dist/server-hub-linux-amd64`에 생겨요.

## hub LXC에 설치

1. Proxmox에서 Debian 12 LXC를 만들고, 빌드하는 컴퓨터에서 `root@<LXC IP>`로 SSH 접속이 되게 해 두세요.
2. 서비스 유닛을 설치해요.

```bash
make install-unit HOST=<LXC IP>
```

3. 바이너리를 올리고 시작해요.

```bash
make deploy HOST=<LXC IP>
```

4. 첫 관리자 비밀번호를 정해요. 터미널이 필요해서 `-t`를 붙여요.

```bash
ssh -t root@<LXC IP> server-hub passwd
```

5. 브라우저에서 `https://<LXC IP>:8443`을 열어요. 자체 서명 인증서라 경고가 한 번 뜨는데, 계속 진행하면 돼요.

## 업데이트

```bash
make deploy HOST=<LXC IP>
```

## 서버 등록

- sudo 권한이 있는 계정을 등록하세요. root도 돼요.
- 입력한 비밀번호는 설치할 때 한 번만 쓰고 버려요.
- 설치가 끝나면 hub가 root로 접속하므로 대상 서버의 sshd에 `PermitRootLogin prohibit-password`가 필요해요 (Debian 기본값). `no`로 돼 있으면 설치가 멈추고 이유를 알려줘요.
- hub에서 네트워크로 닿는 서버만 등록할 수 있어요.

## 백업

`/var/lib/server-hub`를 Proxmox 백업에 포함하세요. hub 키가 여기 들어 있어서, 잃어버리면 등록한 모든 서버를 다시 설치해야 해요.

## 보안

- hub는 등록된 모든 서버에 root로 접속할 수 있어요. 내부망이나 VPN 안에서만 쓰세요.
- 데이터 폴더 권한은 0700이에요.
- 같은 IP에서 5번 틀리면 15분 동안 로그인이 잠겨요.

## 리버스 프록시 뒤에서

`-http`로 실행하면 TLS 없이 평문 HTTP로 받아요. 유닛 파일은 `make install-unit`이 덮어쓰므로 직접 고치지 말고 drop-in으로 바꾸세요.

```bash
systemctl edit server-hub
```

```ini
[Service]
ExecStart=
ExecStart=/usr/local/bin/server-hub -data /var/lib/server-hub -listen 127.0.0.1:8080 -http
```

`systemctl restart server-hub` 후 프록시가 `127.0.0.1:8080`으로 넘기게 하세요. 프록시가 다른 LXC에 있으면 `-listen`을 그 LXC에서 닿는 주소로 바꾸세요.

프록시 설정에서 지켜야 할 것:

- 프록시는 HTTPS로 서비스해야 해요. 세션 쿠키가 항상 `Secure; SameSite=Strict`라서 평문 `http://`로 접속하면 로그인이 유지되지 않아요.
- `Host` 헤더를 그대로 넘겨야 해요. 없으면 상태를 바꾸는 요청이 모두 403이에요.
- 콘솔을 위해 WebSocket 업그레이드를 넘겨야 해요.
- `/api/live`와 설치 진행 스트림은 버퍼링을 꺼야 해요.
- 로그인 잠금은 프록시 IP 기준으로 세요.

nginx 예시:

```nginx
proxy_http_version 1.1;
proxy_read_timeout 1h;
proxy_set_header Host $host;
proxy_set_header Upgrade $http_upgrade;
proxy_set_header Connection "upgrade";
proxy_buffering off;
```

## 서버를 수동으로 지우기

hub가 정리하지 못했을 때, 대상 서버에서 실행해요.

```bash
rm /usr/local/bin/server-hub-agent
```

그리고 `/root/.ssh/authorized_keys`에서 ` server-hub`로 끝나는 줄을 지우세요.

```bash
sed -i '/ server-hub$/d' /root/.ssh/authorized_keys
```

## 문제 해결

- **호스트 키가 달라요**: 서버의 OS를 다시 설치했거나 SSH 호스트 키가 바뀐 경우예요. 정보 수정 화면에서 비밀번호로 다시 설정하고, 새 호스트 키 지문이 서버의 것과 같은지 확인한 뒤 "이 키로 설치"를 누르세요.
- **hub 키로 접속이 거부됐어요**: 서버에서 hub 키 줄이 지워졌거나 root 로그인이 막혀 있어요. 위 "서버 등록"의 sshd 설정을 확인하고 다시 설정하세요.
- **연결 안 됨**: 네트워크, 포트, sshd 상태를 확인하세요.

## 설치 후 확인

테스트용 LXC 한 대와 hub LXC로 아래를 하나씩 확인하세요.

- [ ] `make install-unit HOST=<hub>` 후 `make deploy HOST=<hub>`, `server-hub passwd`, 브라우저 로그인이 된다.
- [ ] sudo 계정과 비밀번호로 테스트 LXC를 등록하면 5단계가 모두 완료되고, 테스트 LXC에서 `grep server-hub /root/.ssh/authorized_keys`가 1줄이다.
- [ ] hub DB에 비밀번호가 없다. hub LXC에서 아래 결과가 0이면 돼요. `sqlite3`가 없으면 `grep`을 쓰세요.

```bash
sqlite3 /var/lib/server-hub/hub.db .dump | grep -c '<비밀번호>'
grep -c '<비밀번호>' /var/lib/server-hub/hub.db*
```

- [ ] 실행 중 탭에서 컨테이너를 중지, 시작, 재시작하면 감사 로그에 3줄이 남는다.
- [ ] 테스트 LXC를 재시작하면 1~2분 뒤 정상으로 돌아온다.
- [ ] 테스트 LXC를 종료하면 카드가 "꺼짐"이고, 5분이 지나도 알림이 없다. Proxmox에서 켜면 정상이 된다.
- [ ] 테스트 LXC의 네트워크를 끊으면 5분 뒤 텔레그램 알림이 1번 오고, 복구하면 "다시 연결됨"이 1번 온다. hub를 재시작해도 중복되지 않는다.
- [ ] 테스트 LXC에서 `rm /etc/ssh/ssh_host_* && ssh-keygen -A`로 호스트 키를 바꾸고 sshd를 재시작하면 카드에 "호스트 키가 달라요"가 뜬다.
- [ ] 호스트 키를 바꾼 서버를 정보 수정 화면에서 비밀번호로 다시 설정하면 "새 호스트 키" 확인이 나오고, "이 키로 설치"를 누르면 정상으로 돌아온다.
- [ ] 웹 콘솔에서 `htop`을 실행하고 브라우저 창 크기를 바꾸면 화면이 따라가고, 한글이 제대로 보인다.
- [ ] 서버를 삭제하면 테스트 LXC에 에이전트와 키 줄이 남지 않는다.

## 라이선스 고지

- 글꼴은 SIL OFL이에요 (`internal/web/static/fonts/OFL.txt`).
- xterm.js는 MIT예요 (`internal/web/static/vendor/LICENSE`).
