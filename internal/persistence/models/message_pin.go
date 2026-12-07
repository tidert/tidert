package models

import "time"

// MessagePin is one message a user pinned in a session (a channel's pinned
// list). The preview fields are a snapshot taken at pin time so the pinned
// list renders without replaying the session history.
type MessagePin struct {
	ID        uint   `gorm:"primaryKey"`
	UserID    string `gorm:"size:128;not null;uniqueIndex:idx_msgpin_user_session_msg,priority:1"`
	SessionID string `gorm:"size:128;not null;uniqueIndex:idx_msgpin_user_session_msg,priority:2"`
	MessageID string `gorm:"size:128;not null;uniqueIndex:idx_msgpin_user_session_msg,priority:3"`
	AppID     string `gorm:"size:128;not null;index"`
	Author    string `gorm:"size:128"`
	Text      string `gorm:"type:text"`
	MessageTs string `gorm:"size:64"`
	CreatedAt time.Time
}
