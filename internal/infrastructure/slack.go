package infrastructure

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"time"

	"google-backup/internal/domain"
)

var _ domain.ErrorNotifier = (*SlackNotifier)(nil)

type SlackNotifier struct {
	webhookURL string
	client     *http.Client
}

func NewSlackNotifier() (*SlackNotifier, error) {
	webhookURL := os.Getenv("SLACK_WEBHOOK_URL")
	if webhookURL == "" {
		return nil, errors.New("SLACK_WEBHOOK_URL is not set")
	}
	return &SlackNotifier{webhookURL: webhookURL, client: &http.Client{Timeout: 10 * time.Second}}, nil
}

func (n *SlackNotifier) Notify(err error) error {
	body, marshalErr := json.Marshal(map[string]string{
		"text": "Google Backupでエラーが発生しました\n\n```\n" + err.Error() + "\n```",
	})
	if marshalErr != nil {
		return fmt.Errorf("marshal slack payload: %w", marshalErr)
	}
	resp, postErr := n.client.Post(n.webhookURL, "application/json", bytes.NewReader(body))
	if postErr != nil {
		return fmt.Errorf("post slack webhook: %w", postErr)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("slack webhook returned status %d", resp.StatusCode)
	}
	return nil
}
