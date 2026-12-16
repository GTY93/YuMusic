// Command yumusic runs the YuMusic server: REST API, media streaming and the
// embedded web client in a single process.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"yumusic/internal/api"
	"yumusic/internal/auth"
	"yumusic/internal/backup"
	"yumusic/internal/config"
	"yumusic/internal/db"
	"yumusic/internal/library"
	"yumusic/internal/logx"
	"yumusic/internal/settings"
	"yumusic/internal/version"
	"yumusic/web"
)

func main() {
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo})))
	if err := run(); err != nil {
		slog.Error("fatal", "error", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	dbPath := filepath.Join(cfg.DataDir, "yumusic.db")
	database, err := db.Open(dbPath)
	if err != nil {
		return err
	}
	defer database.Close()
	if err := db.Migrate(database); err != nil {
		return err
	}
	lg := logx.New(database)
	authSvc := auth.New(database)
	created, generated, err := authSvc.EnsureAdmin(cfg.AdminUser, cfg.AdminPassword)
	if err != nil {
		return err
	}
	if created {
		if generated != "" {
			fmt.Println("================================================================")
			fmt.Println(" YuMusic 首次启动：已创建管理员账号")
			fmt.Println(" 用户名：" + cfg.AdminUser)
			fmt.Println(" 初始密码：" + generated)
			fmt.Println(" 请登录后立即在「设置 → 修改密码」中更换。")
			fmt.Println("================================================================")
		} else {
			slog.Info("initial admin account created", "username", cfg.AdminUser)
		}
		lg.Write("info", "system", "首次启动，初始化管理员账号 "+cfg.AdminUser)
	}
	stSvc, err := settings.New(database)
	if err != nil {
		return err
	}
	// Runtime tunables come from stored settings unless explicitly overridden.
	sv := stSvc.Get()
	if os.Getenv("YM_TRANSCODE_BITRATE") == "" {
		cfg.TranscodeBitrate = sv.TranscodeBitrate
	}
	if os.Getenv("YM_CACHE_LIMIT_MB") == "" && sv.CacheLimitMB > 0 {
		cfg.CacheLimitMB = sv.CacheLimitMB
	}
	if os.Getenv("YM_MAX_TRANSCODES") == "" && sv.TranscodeConcurrency > 0 {
		cfg.MaxTranscodes = sv.TranscodeConcurrency
	}
	for _, tool := range []string{"ffmpeg", "ffprobe"} {
		if _, err := exec.LookPath(tool); err != nil {
			slog.Warn("required media tool not found in PATH", "tool", tool)
			lg.Write("warn", "system", "未找到 "+tool+"，扫描元数据、封面提取与转码将不可用")
		}
	}
	lib := library.New(database, cfg, lg)
	bm := backup.New(database, dbPath, cfg.BackupDir)
	srv := api.New(database, cfg, authSvc, lib, stSvc, lg, bm, web.FS)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go scheduler(ctx, cfg, lib, bm, stSvc, lg)

	// Deliberately no ReadTimeout/WriteTimeout: audio streams and transcodes
	// may legitimately stay open for a long time. IdleTimeout only applies to
	// keep-alive connections waiting for the next request.
	httpSrv := &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 15 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	errCh := make(chan error, 1)
	go func() {
		slog.Info("YuMusic started", "version", version.Version, "addr", httpSrv.Addr, "data", cfg.DataDir, "cache", cfg.CacheDir)
		if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()
	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = httpSrv.Shutdown(shutdownCtx)
	slog.Info("YuMusic stopped")
	return nil
}

// scheduler periodically starts incremental scans and scheduled backups.
func scheduler(ctx context.Context, cfg *config.Config, lib *library.Service, bm *backup.Manager, st *settings.Service, lg *logx.Store) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			sv := st.Get()
			srcs, err := lib.ListSources()
			if err == nil {
				for _, src := range srcs {
					if !src.Enabled || lib.IsScanning(src.ID) {
						continue
					}
					interval := src.ScanInterval
					if interval <= 0 {
						interval = sv.ScanIntervalMinutes
					}
					if interval <= 0 {
						continue
					}
					last := src.LastScanAt
					if last == 0 || time.Since(time.UnixMilli(last)) >= time.Duration(interval)*time.Minute {
						if _, err := lib.StartScan(src.ID); err == nil {
							lg.Write("info", "scan", "定时扫描："+src.Name)
						}
					}
				}
			}
			if sv.BackupIntervalHours > 0 {
				files, err := bm.List()
				if err == nil && (len(files) == 0 || time.Since(time.UnixMilli(files[0].CreatedAt)) >= time.Duration(sv.BackupIntervalHours)*time.Hour) {
					if f, err := bm.Create("scheduled"); err != nil {
						lg.Write("error", "backup", "定时备份失败："+err.Error())
					} else {
						bm.Prune(sv.BackupKeep)
						lg.Write("info", "backup", "定时备份完成："+f.Name)
					}
				}
			}
		}
	}
}
