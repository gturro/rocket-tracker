package mqtt

import (
	"context"
	"log"
	"time"
)

const (
	initialRetryDelay = time.Second
	maxRetryDelay     = 30 * time.Second
)

// Run keeps the MQTT connection alive until ctx is canceled.
func Run(ctx context.Context, opts Options) {
	delay := initialRetryDelay

	for ctx.Err() == nil {
		client, err := newClient(opts, false, false)
		if err == nil {
			log.Println("MQTT connected")
			delay = initialRetryDelay
			err = client.waitForDisconnect(ctx)
			client.Close()
			if ctx.Err() != nil {
				return
			}
			if err == nil {
				log.Println("MQTT connection lost")
			} else {
				log.Printf("MQTT connection lost: %v", err)
			}
		} else {
			log.Printf("MQTT connection failed: %v", err)
		}

		log.Printf("Retrying MQTT connection in %s", delay)
		if !waitForRetry(ctx, delay) {
			return
		}
		delay = nextRetryDelay(delay)
	}
}

func waitForRetry(ctx context.Context, delay time.Duration) bool {
	timer := time.NewTimer(delay)
	defer timer.Stop()

	select {
	case <-timer.C:
		return true
	case <-ctx.Done():
		return false
	}
}

func nextRetryDelay(delay time.Duration) time.Duration {
	if delay >= maxRetryDelay/2 {
		return maxRetryDelay
	}
	return delay * 2
}
