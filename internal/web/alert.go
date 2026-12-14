package web

import (
	"context"
	"log"
	"strings"
	"time"

	"github.com/2junhee07/Server_Management/internal/notify"
	"github.com/2junhee07/Server_Management/internal/rules"
	"github.com/2junhee07/Server_Management/internal/store"
)

func Alerter(st *store.Store, s notify.Sender, th func() rules.Thresholds, now func() time.Time) func(store.Server, rules.Transition, float64) {
	return func(srv store.Server, t rules.Transition, value float64) {
		text := notify.Message(srv.Name, t.Cond, t.Entered, value, th())
		go func() {
			var cfg notify.Config
			if _, err := st.GetSetting(notifyKey, &cfg); err != nil {
				log.Printf("web: server %d: load notify settings: %v", srv.ID, err)
				return
			}
			for _, err := range s.Send(context.Background(), cfg, text) {
				log.Printf("web: server %d: %v", srv.ID, err)
				channel := "디스코드"
				if strings.HasPrefix(err.Error(), "텔레그램 전송 실패:") {
					channel = "텔레그램"
				}
				ev := store.Event{At: now(), ServerID: srv.ID, ServerName: srv.Name, Kind: "alert", Msg: "알림 보내기 실패: " + channel, Actor: "시스템"}
				if err := st.AddEvent(ev); err != nil {
					log.Printf("web: server %d: save notify failure event: %v", srv.ID, err)
				}
			}
		}()
	}
}
