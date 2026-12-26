package locations

import (
	"context"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"
)

const (
	riderGeoKey    = "tomato:riders:geo"
	riderOnlineKey = "tomato:riders:online:"
	riderOnlineTTL = time.Minute
)

// RedisStore keeps each rider's latest GEO position and a 60-second heartbeat.
type RedisStore struct {
	client *redis.Client
}

func NewRedisStore(ctx context.Context, redisURL string) (*RedisStore, error) {
	options, err := redis.ParseURL(redisURL)
	if err != nil {
		return nil, err
	}
	client := redis.NewClient(options)
	if err := client.Ping(ctx).Err(); err != nil {
		_ = client.Close()
		return nil, err
	}
	return &RedisStore{client: client}, nil
}

func (s *RedisStore) Close() error {
	return s.client.Close()
}

func (s *RedisStore) Update(ctx context.Context, riderID int64, latitude, longitude float64) error {
	member := strconv.FormatInt(riderID, 10)
	pipe := s.client.TxPipeline()
	pipe.GeoAdd(ctx, riderGeoKey, &redis.GeoLocation{
		Name: member, Latitude: latitude, Longitude: longitude,
	})
	pipe.Set(ctx, riderOnlineKey+member, "1", riderOnlineTTL)
	_, err := pipe.Exec(ctx)
	return err
}

// Nearby returns online rider IDs nearest-first within radiusKM.
func (s *RedisStore) Nearby(ctx context.Context, latitude, longitude, radiusKM float64, limit int) ([]int64, error) {
	if limit <= 0 {
		return []int64{}, nil
	}
	nearby, err := s.client.GeoSearch(ctx, riderGeoKey, &redis.GeoSearchQuery{
		Longitude:  longitude,
		Latitude:   latitude,
		Radius:     radiusKM,
		RadiusUnit: "km",
		Sort:       "ASC",
	}).Result()
	if err != nil {
		return nil, err
	}
	if len(nearby) == 0 {
		return []int64{}, nil
	}

	pipe := s.client.Pipeline()
	onlineCommands := make([]*redis.IntCmd, len(nearby))
	for index, member := range nearby {
		onlineCommands[index] = pipe.Exists(ctx, riderOnlineKey+member)
	}
	if _, err := pipe.Exec(ctx); err != nil {
		return nil, err
	}

	riderIDs := make([]int64, 0, len(nearby))
	staleMembers := make([]interface{}, 0)
	for index, member := range nearby {
		if onlineCommands[index].Val() == 0 {
			staleMembers = append(staleMembers, member)
			continue
		}
		riderID, err := strconv.ParseInt(member, 10, 64)
		if err != nil {
			continue
		}
		riderIDs = append(riderIDs, riderID)
		if len(riderIDs) == limit {
			break
		}
	}
	if len(staleMembers) > 0 {
		_ = s.client.ZRem(ctx, riderGeoKey, staleMembers...).Err()
	}
	return riderIDs, nil
}
