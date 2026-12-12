// Command rydr is a self-hosted training log for one person.
package main

import (
	"bufio"
	"context"
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	_ "time/tzdata" // time zones without relying on the host or image

	"rydr/internal/auth"
	"rydr/internal/config"
	"rydr/internal/ingest"
	"rydr/internal/photos"
	"rydr/internal/store"
	"rydr/internal/stravaimport"
	"rydr/internal/web"
)

// version is set at build time: -ldflags "-X main.version=…".
var version = "dev"

const usage = `Usage: rydr [command]

Commands:
  serve               run the web server (default)
  import FILE…        import activity files (FIT, GPX, TCX, also .gz)
  import-strava ZIP   take over a Strava account export (can be repeated)
  reprocess           recompute all activities from their original files
  passwd              set a new password for the account (asks on stdin)
  backup FILE         write a consistent copy of the database to FILE
  version             print the version

Configuration is read from environment variables, see README.md.
`

func main() {
	log.SetFlags(log.LstdFlags | log.Lmsgprefix)
	cmd := "serve"
	args := os.Args[1:]
	if len(args) > 0 {
		cmd, args = args[0], args[1:]
	}
	if cmd == "version" {
		fmt.Println(version)
		return
	}
	if cmd == "help" || cmd == "-h" || cmd == "--help" {
		fmt.Print(usage)
		return
	}
	cfg, err := config.FromEnv()
	if err != nil {
		log.Fatal(err)
	}
	st, err := store.Open(cfg.DataDir)
	if err != nil {
		log.Fatalf("open data directory %s: %v", cfg.DataDir, err)
	}
	defer st.Close()
	in := &ingest.Ingester{Store: st, Zone: cfg.Zone}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	switch cmd {
	case "serve":
		srv, err := web.New(cfg, st, in, version)
		if err != nil {
			log.Fatal(err)
		}
		if err := srv.Run(ctx); err != nil {
			log.Fatal(err)
		}
	case "import":
		importFiles(ctx, in, st, args)
	case "import-strava":
		if len(args) != 1 {
			log.Fatal("usage: rydr import-strava export.zip")
		}
		importStrava(ctx, in, st, args[0])
	case "reprocess":
		reprocess(ctx, in, st)
	case "passwd":
		passwd(ctx, st)
	case "backup":
		if len(args) != 1 {
			log.Fatal("usage: rydr backup FILE")
		}
		if err := st.Backup(ctx, args[0]); err != nil {
			log.Fatal(err)
		}
		fmt.Println("database written to", args[0])
	default:
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
}

func importFiles(ctx context.Context, in *ingest.Ingester, st *store.Store, files []string) {
	lang := st.Setting(ctx, "lang", "en")
	var added, dups, failed int
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err == nil {
			var r ingest.Result
			r, err = in.Import(ctx, data, ingest.Options{FileName: filepath.Base(f), Source: "upload", Lang: lang})
			switch {
			case err != nil:
			case r.Duplicate:
				dups++
				fmt.Printf("%s: duplicate of activity %d\n", f, r.ID)
			default:
				added++
				fmt.Printf("%s: activity %d\n", f, r.ID)
			}
		}
		if err != nil {
			failed++
			fmt.Printf("%s: %v\n", f, err)
		}
	}
	fmt.Printf("%d imported, %d duplicates, %d failed\n", added, dups, failed)
}

func reprocess(ctx context.Context, in *ingest.Ingester, st *store.Store) {
	rows, err := st.DB.QueryContext(ctx, "SELECT id FROM activities ORDER BY id")
	if err != nil {
		log.Fatal(err)
	}
	var ids []int64
	for rows.Next() {
		var id int64
		rows.Scan(&id)
		ids = append(ids, id)
	}
	rows.Close()
	failed := 0
	for _, id := range ids {
		if err := in.Reprocess(ctx, id); err != nil {
			failed++
			fmt.Println(err)
		}
	}
	fmt.Printf("%d activities reprocessed, %d failed\n", len(ids)-failed, failed)
}

func passwd(ctx context.Context, st *store.Store) {
	u, err := st.FirstUser(ctx)
	if err != nil {
		log.Fatal("no account yet: open the website to create it")
	}
	fmt.Printf("New password for %s: ", u.Username)
	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil && line == "" {
		log.Fatal(err)
	}
	pw := strings.TrimRight(line, "\r\n")
	if len([]rune(pw)) < 10 {
		log.Fatal("the password needs at least 10 characters")
	}
	hash, err := auth.HashPassword(pw)
	if err != nil {
		log.Fatal(err)
	}
	if err := st.SetPassword(ctx, u.ID, hash); err != nil {
		log.Fatal(err)
	}
	fmt.Println("password changed; all sessions ended")
}

func importStrava(ctx context.Context, in *ingest.Ingester, st *store.Store, zipPath string) {
	im := &stravaimport.Importer{Store: st, Ingest: in, Photos: &photos.Service{Store: st}, Lang: st.Setting(ctx, "lang", "en")}
	last := -1
	p, err := im.Run(ctx, zipPath, func(p stravaimport.Progress) {
		if p.Total > 0 && p.Done*10/p.Total != last {
			last = p.Done * 10 / p.Total
			fmt.Printf("%d/%d\n", p.Done, p.Total)
		}
	})
	for _, e := range p.Errors {
		fmt.Println("error:", e)
	}
	fmt.Printf("%d new, %d linked to existing, %d imported before, %d failed, %d photos (%d listed but not in the export), %d rides given their bike\n",
		p.Added, p.Linked, p.Skipped, p.Failed, p.Photos, p.NoPhoto, p.Bikes)
	if err != nil {
		log.Fatal(err)
	}
}
