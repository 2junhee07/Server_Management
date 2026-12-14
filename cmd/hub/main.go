package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/2junhee07/Server_Management/internal/agentbin"
	"github.com/2junhee07/Server_Management/internal/auth"
	"github.com/2junhee07/Server_Management/internal/conn"
	"github.com/2junhee07/Server_Management/internal/install"
	"github.com/2junhee07/Server_Management/internal/notify"
	"github.com/2junhee07/Server_Management/internal/rules"
	"github.com/2junhee07/Server_Management/internal/sshx"
	"github.com/2junhee07/Server_Management/internal/store"
	"github.com/2junhee07/Server_Management/internal/version"
	"github.com/2junhee07/Server_Management/internal/web"
)

const defaultDataDir = "/var/lib/server-hub"

func main() {
	syscall.Umask(0o077)
	if len(os.Args) > 1 && os.Args[1] == "passwd" {
		if err := passwd(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	data := flag.String("data", defaultDataDir, "데이터 폴더")
	listen := flag.String("listen", ":8443", "접속 받을 주소")
	certFile := flag.String("tls-cert", "", "TLS 인증서 파일 (없으면 데이터 폴더의 tls.crt)")
	keyFile := flag.String("tls-key", "", "TLS 개인 키 파일 (없으면 데이터 폴더의 tls.key)")
	plain := flag.Bool("http", false, "TLS 없이 평문 HTTP로 받기 (프록시 뒤에서)")
	flag.Parse()
	if err := run(*data, *listen, *certFile, *keyFile, *plain); err != nil {
		log.Fatal(err)
	}
}

func run(data, listen, certFile, keyFile string, plain bool) error {
	if err := prepareDataDir(data); err != nil {
		return err
	}
	signer, pubKey, err := loadHubKey(filepath.Join(data, "hub_ed25519"))
	if err != nil {
		return err
	}
	if !plain {
		switch {
		case certFile == "" && keyFile == "":
			certFile, keyFile = filepath.Join(data, "tls.crt"), filepath.Join(data, "tls.key")
			if err := ensureCert(certFile, keyFile); err != nil {
				return err
			}
		case certFile == "" || keyFile == "":
			return errors.New("-tls-cert와 -tls-key는 함께 지정하세요")
		}
	}
	st, err := store.Open(filepath.Join(data, "hub.db"))
	if err != nil {
		return err
	}
	defer st.Close()

	inst := &install.Installer{HubSigner: signer, HubPubKey: pubKey, Agent: agentbin.Binary, AgentVersion: agentbin.Version(), Dial: sshx.Dial}
	sender := notify.Sender{}
	var mgr *conn.Manager
	thresholds := func() rules.Thresholds { return mgr.Thresholds() }
	mgr = conn.New(conn.Deps{
		Store:        st,
		Signer:       signer,
		Installer:    inst,
		AgentVersion: agentbin.Version(),
		Dial:         sshx.Dial,
		Now:          time.Now,
		Alert:        web.Alerter(st, sender, thresholds, time.Now),
	})

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := mgr.Start(ctx); err != nil {
		return err
	}
	srv := &http.Server{
		Addr: listen,
		Handler: web.New(web.Deps{
			Store:     st,
			Manager:   mgr,
			Installer: inst,
			Sessions:  auth.NewSessions(7 * 24 * time.Hour),
			Limiter:   auth.NewLimiter(5, 15*time.Minute),
			Sender:    sender,
			Now:       time.Now,
		}),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
		BaseContext:       func(net.Listener) context.Context { return ctx },
	}
	serveErr := make(chan error, 1)
	go func() {
		if plain {
			serveErr <- srv.ListenAndServe()
		} else {
			serveErr <- srv.ListenAndServeTLS(certFile, keyFile)
		}
	}()
	log.Printf("server-hub %s listening on %s", version.Version, listen)

	var listenErr error
	select {
	case listenErr = <-serveErr:
	case <-ctx.Done():
	}
	stop()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		log.Printf("shutdown: %v", err)
	}
	mgr.Wait()
	return listenErr
}

func passwd(args []string) error {
	flags := flag.NewFlagSet("passwd", flag.ExitOnError)
	data := flags.String("data", defaultDataDir, "데이터 폴더")
	flags.Usage = func() { fmt.Fprintln(os.Stderr, "사용법: server-hub passwd [-data DIR]") }
	flags.Parse(args)
	if flags.NArg() > 0 {
		flags.Usage()
		os.Exit(2)
	}
	first, second, err := readPasswordTwice()
	if err != nil {
		return err
	}
	if first != second {
		return errors.New("비밀번호가 서로 달라요.")
	}
	hash, err := auth.HashPassword(first)
	if err != nil {
		return err
	}
	if err := prepareDataDir(*data); err != nil {
		return err
	}
	st, err := store.Open(filepath.Join(*data, "hub.db"))
	if err != nil {
		return err
	}
	defer st.Close()
	if err := st.SetSetting("admin_password_hash", hash); err != nil {
		return err
	}
	if err := st.AddEvent(store.Event{At: time.Now(), Kind: "audit", Msg: "관리자 비밀번호 설정 (CLI)", Actor: "admin"}); err != nil {
		return err
	}
	fmt.Fprintln(os.Stderr, "관리자 비밀번호를 설정했어요.")
	return nil
}

func stty(arg string) error {
	cmd := exec.Command("stty", arg)
	cmd.Stdin = os.Stdin
	return cmd.Run()
}

func readPasswordTwice() (string, string, error) {
	hidden := stty("-echo") == nil
	if hidden {
		defer stty("echo")
		interrupted := make(chan os.Signal, 1)
		signal.Notify(interrupted, os.Interrupt, syscall.SIGTERM, syscall.SIGQUIT, syscall.SIGTSTP)
		defer signal.Stop(interrupted)
		go func() {
			<-interrupted
			stty("echo")
			fmt.Fprintln(os.Stderr)
			os.Exit(130)
		}()
	}
	in := bufio.NewReader(os.Stdin)
	first, err := promptLine(in, "새 비밀번호: ", hidden)
	if err != nil {
		return "", "", err
	}
	second, err := promptLine(in, "한 번 더 입력: ", hidden)
	return first, second, err
}

func promptLine(in *bufio.Reader, prompt string, hidden bool) (string, error) {
	fmt.Fprint(os.Stderr, prompt)
	line, err := in.ReadString('\n')
	if hidden {
		fmt.Fprintln(os.Stderr)
	}
	if err != nil && !(errors.Is(err, io.EOF) && line != "") {
		return "", errors.New("비밀번호를 읽지 못했어요.")
	}
	return strings.TrimRight(line, "\r\n"), nil
}
