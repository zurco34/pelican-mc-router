package notifications

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"time"
)

type signal struct {
	subject, state string
	event          Event
	actionable     bool
}

type executor interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

func (s *Service) observe(ctx context.Context, signals []signal, now time.Time) error {
	if len(signals) == 0 || s.vault == nil || s.transport == nil {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	channels := []Channel{}
	for _, id := range []string{"discord", "http"} {
		channel, err := load(ctx, tx, id)
		if err != nil {
			return err
		}
		if channel.Enabled {
			channels = append(channels, channel)
		}
	}
	if len(channels) == 0 {
		return nil
	}
	counts := map[Event]int{}
	for _, sig := range signals {
		var previous string
		err := tx.QueryRowContext(ctx, "SELECT state FROM notification_states WHERE subject=?", sig.subject).Scan(&previous)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if previous != sig.state {
			if _, err := tx.ExecContext(ctx, `INSERT INTO notification_states VALUES(?,?,?) ON CONFLICT(subject) DO UPDATE SET state=excluded.state,changed_at=excluded.changed_at`, sig.subject, sig.state, now.Unix()); err != nil {
				return err
			}
			recovery := sig.event == ServerRecovered || sig.event == PanelRecovered
			if sig.actionable || recovery && previous == "offline" {
				counts[sig.event]++
			}
		}
	}
	for _, c := range channels {
		for event, count := range counts {
			if !slices.Contains(c.Events, event) {
				continue
			}
			due := now.Unix() + int64(c.DelaySeconds)
			if _, err := tx.ExecContext(ctx, `INSERT INTO notification_queue (channel,event,count,due) VALUES(?,?,?,?)
   ON CONFLICT(channel,event) DO UPDATE SET count=min(?,count+excluded.count),
   due=CASE WHEN count=0 THEN max(due,excluded.due) ELSE due END`, c.ID, event, count, due, maxCount); err != nil {
				return err
			}
		}
	}
	_, err = tx.ExecContext(ctx, `DELETE FROM notification_states WHERE changed_at < ? OR (changed_at,subject) <
   (SELECT changed_at,subject FROM notification_states ORDER BY changed_at DESC,subject DESC LIMIT 1 OFFSET 19999)`, now.Add(-30*24*time.Hour).Unix())
	if err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Service) process(ctx context.Context, now time.Time) error {
	s.operation.Lock()
	defer s.operation.Unlock()
	var id string
	var event Event
	var count, attempt int
	err := s.db.QueryRowContext(ctx, `SELECT channel,event,count,attempts FROM notification_queue WHERE count>0 AND due<=? ORDER BY due,channel,event LIMIT 1`, now.Unix()).Scan(&id, &event, &count, &attempt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	c, err := load(ctx, s.db, id)
	if err != nil {
		return err
	}
	if !c.Enabled {
		return nil
	}
	result := s.send(ctx, c, event, count)

	persist, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
	defer cancel()
	tx, err := s.db.BeginTx(persist, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := s.recordDelivery(persist, tx, id, event, count, now.Unix(), result.outcome); err != nil {
		return err
	}
	if result.retry && attempt < 3 {
		delay := max(time.Duration(15<<attempt)*time.Second, result.retryAfter)
		_, err = tx.ExecContext(persist, `UPDATE notification_queue SET attempts=attempts+1,due=? WHERE channel=? AND event=?`, now.Add(delay).Unix(), id, event)
	} else {
		_, err = tx.ExecContext(persist, `UPDATE notification_queue SET count=max(0,count-?),attempts=0,due=? WHERE channel=? AND event=?`, count, now.Unix()+int64(c.CooldownSeconds), id, event)
	}
	if err != nil {
		return err
	}
	return tx.Commit()
}

func retryAfter(raw string, now time.Time) time.Duration {
	if seconds, err := strconv.ParseInt(raw, 10, 32); err == nil {
		return min(time.Hour, max(0, time.Duration(seconds)*time.Second))
	}
	if when, err := http.ParseTime(raw); err == nil {
		return min(time.Hour, max(0, when.Sub(now)))
	}
	return 0
}

func (s *Service) recordDelivery(ctx context.Context, db executor, id string, event Event, count int, when int64, outcome string) error {
	if _, err := db.ExecContext(ctx, `INSERT INTO notification_history(channel,event,count,at,outcome) VALUES(?,?,?,?,?)`, id, event, count, when, outcome); err != nil {
		return err
	}
	_, err := db.ExecContext(ctx, `DELETE FROM notification_history WHERE id <= (SELECT id FROM notification_history ORDER BY id DESC LIMIT 1 OFFSET 199)`)
	return err
}
