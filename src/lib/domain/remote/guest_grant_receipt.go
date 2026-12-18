package remote

import "time"

type GuestGrantReceipt struct {
	ID             string    `json:"id"`
	Host           string    `json:"host"`
	Run            string    `json:"run"`
	Guests         int       `json:"guests"`
	ExpiresAt      time.Time `json:"expires_at"`
	BrokerKey      string    `json:"broker_key"`
	PersistentNode string    `json:"persistent_node,omitempty"`
}
