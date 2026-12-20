package db

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"time"

	"github.com/jinzhu/gorm"
)

type MCPConnection struct {
	ID         int
	UserID     int `gorm:"not null; index" sql:"type:int REFERENCES users(id) ON DELETE CASCADE"`
	Name       string
	TokenHash  []byte `gorm:"not null; unique_index" json:"-"`
	CreatedAt  time.Time
	LastUsedAt *time.Time
}

func (db *DB) CreateMCPConnection(userID int, name string) (string, error) {
	var secret [32]byte
	rand.Read(secret[:])
	token := hex.EncodeToString(secret[:])
	hash := sha256.Sum256([]byte(token))
	if err := db.Create(&MCPConnection{UserID: userID, Name: name, TokenHash: hash[:]}).Error; err != nil {
		return "", err
	}
	return token, nil
}

func (db *DB) LookupMCPConnection(token string) (*MCPConnection, error) {
	hash := sha256.Sum256([]byte(token))
	var conn MCPConnection
	if err := db.Where("token_hash = ?", hash[:]).First(&conn).Error; err != nil {
		return nil, err
	}
	return &conn, nil
}

func (db *DB) AuthenticateMCP(token string) (*User, error) {
	conn, err := db.LookupMCPConnection(token)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	user, err := db.GetUserByID(conn.UserID)
	if err != nil || user == nil {
		return nil, err
	}
	// Avoid a write for every MCP message. Usage tracking is best effort.
	if conn.LastUsedAt == nil || time.Since(*conn.LastUsedAt) >= time.Minute {
		db.Model(conn).UpdateColumn("last_used_at", time.Now())
	}
	return user, nil
}
