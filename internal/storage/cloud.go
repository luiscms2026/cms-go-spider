package storage

import "context"

type CloudStore struct {
	cfg CloudConfig
}

func NewCloudStore(cfg CloudConfig) *CloudStore {
	return &CloudStore{cfg: cfg}
}

func (s *CloudStore) SaveFromURL(context.Context, SaveRequest) (string, error) {
	return "", ErrCloudNotImplemented
}

func (s *CloudStore) SavePlaintext(context.Context, SaveRequest, []byte) (string, error) {
	return "", ErrCloudNotImplemented
}
