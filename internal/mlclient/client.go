package mlclient

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"

	"putra-trade/internal/config"
	"putra-trade/internal/errs"
	"putra-trade/internal/mlclient/pb"
)

// Client dials the existing Python ML gRPC server once and reuses the
// connection for every call. It applies a per-call timeout from config.
type Client struct {
	conn    *grpc.ClientConn
	client  pb.ShipmentServiceClient
	timeout time.Duration
}

// New creates the gRPC client described by the ML config section. The
// connection is established lazily by grpc.NewClient.
func New(cfg config.MLConfig) (*Client, error) {
	addr := cfg.Addr
	if addr == "" {
		addr = "127.0.0.1:50051"
	}

	opts := []grpc.DialOption{}
	if cfg.TLS {
		opts = append(opts, grpc.WithTransportCredentials(credentials.NewTLS(&tls.Config{
			MinVersion: tls.VersionTLS12,
		})))
	} else {
		opts = append(opts, grpc.WithTransportCredentials(insecure.NewCredentials()))
	}

	conn, err := grpc.NewClient(addr, opts...)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errs.Unavailable("failed to create ml server client"), err)
	}

	timeout := cfg.PredictTimeout
	if timeout <= 0 {
		timeout = 20 * time.Second
	}

	return &Client{
		conn:    conn,
		client:  pb.NewShipmentServiceClient(conn),
		timeout: timeout,
	}, nil
}

// Close releases the gRPC connection.
func (c *Client) Close() error {
	if c == nil || c.conn == nil {
		return nil
	}
	return c.conn.Close()
}

// ListModels returns the tickers known to the ML server.
func (c *Client) ListModels(ctx context.Context) ([]string, error) {
	ctx, cancel := c.withTimeout(ctx)
	defer cancel()

	resp, err := c.client.ListModels(ctx, &pb.ListModelRequest{})
	if err != nil {
		return nil, mapError(err)
	}

	tickers := resp.GetTickers()
	out := make([]string, 0, len(tickers))
	out = append(out, tickers...)
	return out, nil
}

// GetModelInfo returns the full metadata and ordered feature schema of a model.
func (c *Client) GetModelInfo(ctx context.Context, ticker string) (ModelInfo, error) {
	ctx, cancel := c.withTimeout(ctx)
	defer cancel()

	resp, err := c.client.GetModelInfo(ctx, &pb.GetModelInfoRequest{Ticker: ticker})
	if err != nil {
		return ModelInfo{}, mapError(err)
	}
	return modelInfoFromProto(resp)
}

// Predict sends engineered features to the ML server and maps the response
// into the manager-facing shape.
func (c *Client) Predict(ctx context.Context, req PredictRequest) (PredictResponse, error) {
	ctx, cancel := c.withTimeout(ctx)
	defer cancel()

	features := make([]*pb.NamedFeature, 0, len(req.Features))
	for _, f := range req.Features {
		features = append(features, &pb.NamedFeature{Name: f.Name, Value: f.Value})
	}

	resp, err := c.client.Predict(ctx, &pb.PredictRequest{
		Ticker:              req.Ticker,
		Features:            features,
		PredictionTimestamp: req.PredictionTimestamp,
	})
	if err != nil {
		return PredictResponse{}, mapError(err)
	}
	return predictResponseFromProto(resp)
}

// withTimeout applies the configured per-call timeout.
func (c *Client) withTimeout(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(ctx, c.timeout)
}

// mapError converts gRPC status codes into classified backend errors and keeps
// raw status text out of client responses. Both the classified error and the
// raw cause are wrapped so the cause survives to boundary logs.
func mapError(err error) error {
	if errors.Is(err, context.Canceled) {
		return err
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("%w: %w", errs.Timeout("ml server request timed out"), err)
	}

	st, ok := status.FromError(err)
	if !ok {
		return fmt.Errorf("%w: %w", errs.Upstream("ml server request failed"), err)
	}

	switch st.Code() {
	case codes.Unavailable:
		return fmt.Errorf("%w: %w", errs.Unavailable("ml server is unavailable"), err)
	case codes.DeadlineExceeded:
		return fmt.Errorf("%w: %w", errs.Timeout("ml server request timed out"), err)
	case codes.InvalidArgument:
		return fmt.Errorf("%w: %w", errs.Invalid("ml server rejected the request"), err)
	case codes.NotFound:
		return fmt.Errorf("%w: %w", errs.NotFound("ml server model not found"), err)
	case codes.Canceled:
		return context.Canceled
	default:
		return fmt.Errorf("%w: %w", errs.Upstream("ml server request failed"), err)
	}
}
