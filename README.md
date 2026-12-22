<div align="center">

<img src="internal/web/static/icon.svg" width="96" alt="server-hub 아이콘">

# server-hub

여러 Linux 서버를 한 화면에서 보고 관리하는 웹 콘솔이에요.<br>
SSH 정보만 넣으면 hub가 알아서 에이전트를 설치하고, 바로 대시보드에 띄워요.

![버전 0.1.0 개발 중](https://img.shields.io/badge/%EB%B2%84%EC%A0%84-0.1.0%20%EA%B0%9C%EB%B0%9C%20%EC%A4%91-34F58A?labelColor=000000)
![Go 1.27](https://img.shields.io/badge/Go-1.27-34F58A?logo=go&logoColor=34F58A&labelColor=000000)
![Linux amd64 | arm64](https://img.shields.io/badge/Linux-amd64%20%7C%20arm64-34F58A?logo=linux&logoColor=34F58A&labelColor=000000)

</div>

<img src="docs/dashboard.png" alt="대시보드 화면">

<table>
  <tr>
    <td align="center"><img src="docs/detail.png" alt="서버 상세 화면"><br>서버 상세</td>
    <td align="center"><img src="docs/running.png" alt="실행 중 화면"><br>실행 중</td>
    <td align="center"><img src="docs/add.png" alt="서버 추가 화면"><br>서버 추가</td>
  </tr>
</table>

<sub>화면의 서버 이름과 주소는 예시예요.</sub>

## 기능

- **SSH로 등록** — IP, 포트, 계정, 비밀번호만 넣으면 hub가 접속해서 에이전트를 설치해요. 비밀번호는 설치할 때 한 번만 쓰고 저장하지 않아요.
- **대시보드** — 서버마다 CPU, 메모리, 디스크, 네트워크, 전력과 최근 60분 CPU 기록을 그룹별 카드로 보여줘요.
- **서버 상세** — 1시간, 24시간, 7일 사용량 그래프와 운영체제, CPU, 부하 평균을 봐요.
- **실행 중** — Docker 컨테이너를 시작, 중지, 재시작하고 멈춘 컨테이너는 삭제해요. 열린 포트, 많이 쓰는 프로세스, systemd 서비스도 봐요.
- **전력** — 서버 전력계, CPU 전력(RAPL), NVIDIA GPU에서 읽어서 서버별, 그룹별, 전체 합계를 보여줘요.
- **웹 콘솔** — 브라우저에서 바로 서버 터미널을 열어요.
- **재시작, 종료** — 서버 이름을 한 번 더 입력해야 실행돼요.
- **알림** — 응답이 없거나 디스크, CPU, 메모리가 기준을 넘으면 텔레그램이나 디스코드로 알려줘요.
- **로그** — 로그인, 서버 등록과 수정, 컨테이너와 전원 조작, 웹 콘솔 접속, 알림이 모두 로그 탭에 남아요.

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

- [ ] 실행 중 탭에서 컨테이너를 중지, 시작, 재시작하면 로그 탭에 3줄이 남는다.
- [ ] 테스트 LXC를 재시작하면 1~2분 뒤 정상으로 돌아온다.
- [ ] 테스트 LXC를 종료하면 카드가 "꺼짐"이고, 5분이 지나도 알림이 없다. Proxmox에서 켜면 정상이 된다.
- [ ] 테스트 LXC의 네트워크를 끊으면 5분 뒤 텔레그램 알림이 1번 오고, 복구하면 "다시 연결됨"이 1번 온다. hub를 재시작해도 중복되지 않는다.
- [ ] 테스트 LXC에서 `rm /etc/ssh/ssh_host_* && ssh-keygen -A`로 호스트 키를 바꾸고 sshd를 재시작하면 카드에 "호스트 키가 달라요"가 뜬다.
- [ ] 호스트 키를 바꾼 서버를 정보 수정 화면에서 비밀번호로 다시 설정하면 "새 호스트 키" 확인이 나오고, "이 키로 설치"를 누르면 정상으로 돌아온다.
- [ ] 웹 콘솔에서 `htop`을 실행하고 브라우저 창 크기를 바꾸면 화면이 따라가고, 한글이 제대로 보인다.
- [ ] 서버를 삭제하면 테스트 LXC에 에이전트와 키 줄이 남지 않는다.

## 개발 방식

### 브랜치

- 버전마다 브랜치를 따로 둬요. 지금은 `0.1.0` 브랜치에서 개발해요.
- 작업은 버전 브랜치에 커밋하고, `main`에는 PR로만 합쳐요. `main`에 직접 커밋하지 않아요.

### 버전 표기

- `0.1.0_날짜` 형식이에요. 같은 날 두 번째 커밋부터 `-1`, `-2`를 붙여요.
  - 예: `0.1.0_20261215`, `0.1.0_20261215-1`
- `make`가 마지막 커밋 날짜와 그날 몇 번째 커밋인지 보고 자동으로 붙여요. 직접 정하려면 `make hub VERSION=...`을 쓰세요.
- hub는 버전이 다른 에이전트를 자동으로 업데이트해요. 커밋하지 않은 수정은 버전이 안 바뀌니까, 배포는 커밋한 뒤에 하세요.

### 커밋 메시지

- `종류: 요약` 한 줄로 써요. 요약은 영어 소문자로 시작하고 마침표를 찍지 않아요.

| 종류 | 언제 |
|---|---|
| `feat` | 기능이나 화면이 바뀔 때 |
| `fix` | 버그를 고칠 때 |
| `build` | 빌드, 배포, 버전 설정 |
| `docs` | 문서만 바꿀 때 |
| `test` | 테스트만 바꿀 때 |
| `refactor` | 동작은 그대로 두고 코드를 정리할 때 |

```text
feat: green on black theme and app icon
fix: fast inventory on busy docker hosts, split log into its own tab
```

### PR

- 제목은 `0.1.0: 한 줄 요약`으로 써요.
- 본문은 아래 세 부분으로 정리해요. 커밋 목록을 그대로 붙이지 말고, 쓰는 사람 입장에서 무엇이 달라졌는지 써요.

```markdown
## 바뀐 내용
- 화면이나 동작 기준으로 달라진 것 한 줄씩

## 영향
- 배포할 때 알아야 할 것 (에이전트 업데이트, 설정, 데이터)

## 확인
- 직접 돌려 본 테스트와 결과
```

## 라이선스 고지

- 글꼴은 SIL OFL이에요 (`internal/web/static/fonts/OFL.txt`).
- xterm.js는 MIT예요 (`internal/web/static/vendor/LICENSE`).
