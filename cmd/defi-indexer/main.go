package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"eth-defi-indexer/internal/api"
	"eth-defi-indexer/internal/config"
	"eth-defi-indexer/internal/gas"
	"eth-defi-indexer/internal/indexer"
	"eth-defi-indexer/internal/store"
	"eth-defi-indexer/web"

	"github.com/ethereum/go-ethereum/ethclient"
)

func main() {
	if err := loadDotEnv(".env"); err != nil {
		log.Fatalf("read .env: %v", err)
	}

	var (
		mode       = flag.String("mode", envString("MODE", "serve"), "run mode: all, index, serve, init, backfill")
		configPath = flag.String("config", envString("CONFIG_PATH", "configs/projects.json"), "project configuration path")
		dbURL      = flag.String("db", "", "PostgreSQL connection URL (defaults to DATABASE_URL or PG* environment)")
		rpcURL     = flag.String("rpc", "", "Ethereum RPC URL (defaults to ETH_RPC_URL)")
		listenAddr = flag.String("listen", envString("LISTEN_ADDR", ":18080"), "HTTP listen address")
		once       = flag.Bool("once", false, "index at most one batch and exit (index mode only)")
		project    = flag.String("project", "opensea", "project to backfill (backfill mode only)")
		blocks     = flag.Uint64("blocks", 600, "maximum already-indexed blocks to backfill")
	)
	flag.Parse()
	*rpcURL = defaultFromEnv(*rpcURL, "ETH_RPC_URL")
	switch *mode {
	case "index", "all", "backfill":
		if *rpcURL == "" {
			log.Fatalf("ETH_RPC_URL is required in %s mode", *mode)
		}
	case "init", "serve":
	default:
		log.Fatalf("unsupported mode %q", *mode)
	}

	cfg, err := config.Load(*configPath)
	if err != nil {
		log.Fatalf("load config: %v", err)
	}
	if rawStartBlock := os.Getenv("START_BLOCK"); rawStartBlock != "" {
		startBlock, err := strconv.ParseUint(rawStartBlock, 10, 64)
		if err != nil {
			log.Fatalf("invalid START_BLOCK: %v", err)
		}
		cfg.Chain.StartBlock = startBlock
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	dbCtx, cancelDB := context.WithTimeout(ctx, 20*time.Second)
	st, err := store.Open(dbCtx, defaultFromEnv(*dbURL, "DATABASE_URL"))
	cancelDB()
	if err != nil {
		log.Fatalf("open store: %v", err)
	}
	defer st.Close()

	var tracker *gas.Tracker
	if (*mode == "serve" || *mode == "all") && cfg.Chain.ChainID == 1 {
		if gasURL := envString("GAS_RPC_URL", envString("ETH_RPC_URL", "https://mainnet.gateway.tenderly.co")); gasURL != "off" {
			gasCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
			gasClient, err := ethclient.DialContext(gasCtx, gasURL)
			cancel()
			if err != nil {
				log.Print("Gas tracker disabled: could not connect to configured provider")
			} else {
				defer gasClient.Close()
				tracker = gas.New(gasClient)
			}
		}
	}
	apiServer := api.NewServer(cfg, st, web.Assets, tracker)

	switch *mode {
	case "init":
		log.Print("PostgreSQL schema initialized")
		return
	case "serve":
		if err := runHTTPServer(ctx, *listenAddr, apiServer.Handler()); err != nil {
			log.Fatalf("http server: %v", err)
		}
		return
	}

	rpcCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	client, err := ethclient.DialContext(rpcCtx, *rpcURL)
	cancel()
	if err != nil {
		log.Fatalf("connect rpc: %v", err)
	}
	defer client.Close()

	idx := indexer.NewIndexer(cfg, st, client, nil)
	if *mode == "backfill" {
		if err := idx.ValidateChain(ctx); err != nil {
			log.Fatalf("validate chain: %v", err)
		}
		if err := idx.BackfillProject(ctx, *project, *blocks); err != nil {
			log.Fatalf("backfill: %v", err)
		}
		return
	}
	if *mode == "index" {
		if *once {
			if err := idx.ValidateChain(ctx); err != nil {
				log.Fatalf("validate chain: %v", err)
			}
			synced, err := idx.SyncOnce(ctx)
			if err != nil {
				log.Fatalf("sync once: %v", err)
			}
			if synced {
				log.Printf("one indexing batch completed")
			} else {
				log.Printf("already up to date")
			}
			return
		}
		if err := idx.Run(ctx); err != nil && !errors.Is(err, context.Canceled) {
			log.Fatalf("indexer: %v", err)
		}
		return
	}

	if err := runAll(ctx, idx, *listenAddr, apiServer.Handler()); err != nil && !errors.Is(err, context.Canceled) {
		log.Fatalf("run: %v", err)
	}
}

func runAll(ctx context.Context, idx *indexer.Indexer, listenAddr string, handler http.Handler) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	errCh := make(chan error, 2)
	go func() {
		errCh <- idx.Run(ctx)
	}()
	go func() {
		errCh <- runHTTPServer(ctx, listenAddr, handler)
	}()

	first := <-errCh
	cancel()
	second := <-errCh
	for _, err := range []error{first, second} {
		if err == nil || errors.Is(err, http.ErrServerClosed) || errors.Is(err, context.Canceled) {
			continue
		}
		return err
	}
	return nil
}

func runHTTPServer(ctx context.Context, listenAddr string, handler http.Handler) error {
	server := &http.Server{
		Addr:              listenAddr,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
	}
	errCh := make(chan error, 1)
	go func() {
		log.Printf("dashboard listening at %s", displayListenURL(listenAddr))
		if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
			return
		}
		errCh <- nil
	}()
	select {
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = server.Shutdown(shutdownCtx)
		return <-errCh
	case err := <-errCh:
		return err
	}
}

func displayListenURL(listenAddr string) string {
	if strings.HasPrefix(listenAddr, ":") {
		return "http://localhost" + listenAddr
	}
	return "http://" + listenAddr
}

func envString(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

func defaultFromEnv(value, key string) string {
	if value != "" {
		return value
	}
	return os.Getenv(key)
}

func loadDotEnv(path string) error {
	file, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer file.Close()

	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		value = strings.TrimSpace(value)
		value = strings.Trim(value, `"'`)
		if key != "" && os.Getenv(key) == "" {
			_ = os.Setenv(key, value)
		}
	}
	return scanner.Err()
}

func init() {
	log.SetFlags(log.LstdFlags | log.Lmicroseconds)
	log.SetPrefix("defi-indexer ")
}
