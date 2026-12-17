package observability

import (
	"log"
	"time"
)

func Stage(session, name string) func(error) {
	started := time.Now()
	log.Printf("digest %s: stage=%s event=start", session, name)
	return func(err error) {
		status := "ok"
		if err != nil {
			status = "error"
		}
		log.Printf("digest %s: stage=%s event=complete status=%s duration=%s", session, name, status, time.Since(started).Round(time.Millisecond))
	}
}
