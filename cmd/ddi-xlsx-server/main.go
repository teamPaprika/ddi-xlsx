package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/teamPaprika/ddi-xlsx/internal/datapackage"
	"github.com/teamPaprika/ddi-xlsx/internal/s3upload"
	"github.com/teamPaprika/ddi-xlsx/kosac/check"
)

func main() {
	cfg := loadConfigFromEnv()

	var uploader Uploader
	if cfg.uploadConfigured() {
		c, err := s3upload.NewClient(s3upload.Config{
			Endpoint:  cfg.S3Endpoint,
			Bucket:    cfg.S3Bucket,
			Region:    cfg.S3Region,
			AccessKey: cfg.S3AccessKey,
			SecretKey: cfg.S3SecretKey,
			PathStyle: cfg.S3PathStyle,
		})
		if err != nil {
			log.Fatalf("S3 클라이언트 초기화 실패: %v", err)
		}
		uploader = c
	} else {
		log.Printf("경고: S3_ENDPOINT/S3_ACCESS_KEY/S3_SECRET_KEY 미설정 — 변환·검증만 가능하며 Ncloud 전송은 비활성화됩니다.")
	}

	xsdVal := datapackage.NewXMLLintValidator()
	defer xsdVal.Close()
	var xsdFn check.Validator
	if xsdVal.Available() {
		xsdFn = xsdVal.Validate
	} else {
		log.Printf("경고: xmllint를 찾을 수 없어 DDI 2.5 XSD 검사를 건너뜁니다.")
	}

	srv, err := newServer(cfg, uploader, xsdFn, os.Stdout)
	if err != nil {
		log.Fatalf("서버 초기화 실패: %v", err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	srv.store.startSweeper(ctx)

	httpServer := &http.Server{
		Addr:              cfg.ListenAddr,
		Handler:           srv,
		ReadHeaderTimeout: 15 * time.Second,
	}

	go func() {
		<-ctx.Done()
		shutCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_ = httpServer.Shutdown(shutCtx)
	}()

	log.Printf("ddi-xlsx-server listening on %s (basePath=%q, env=%s, bucket=%s, forceUpload=%v)",
		cfg.ListenAddr, cfg.BasePath, cfg.TargetEnv, cfg.S3Bucket, cfg.AllowForceUpload)
	if err := httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatalf("서버 오류: %v", err)
	}
}
