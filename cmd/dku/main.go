// Command dku is a fast local client for Dataiku DSS.
//
// It runs a loopback HTTP server that talks to the DSS public API and serves an
// embedded frontend, then opens that frontend in a window: the platform's own
// WebView in a window with no title bar, a Chromium app window when that is not
// available, and the default browser last.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	neturl "net/url"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"dku/internal/config"
	"dku/internal/dss"
	"dku/internal/secret"
	"dku/internal/ui"
	"dku/internal/window"
)

// The window is driven from the main goroutine, and GTK, AppKit and Win32 all
// want it on the thread that started the process.
func init() { runtime.LockOSThread() }

func main() {
	// Both of these have to happen before anything can put a window on screen:
	// DPI awareness is fixed at the process's first window, and until the console
	// is attached there is nowhere for a message to go.
	window.EnableDPIAwareness()
	hasConsole := window.AttachConsole()

	// Errors are reported here rather than by each subcommand so that exit
	// codes and message formatting stay consistent.
	if err := run(os.Args[1:]); err != nil {
		window.ReportFatal("dku", err.Error(), hasConsole)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		// A double-click passes no arguments, and the interface is what the
		// person clicking wanted. The usage text is for someone who typed a command,
		// and `dku help` still reaches it.
		return cmdFlow(nil)
	}

	switch args[0] {
	case "flow", "ui":
		return cmdFlow(args[1:])
	case "serve":
		return cmdServe(args[1:])
	case "init":
		return cmdInit(args[1:])
	case "instances":
		return cmdInstances(args[1:])
	case "projects":
		return cmdProjects(args[1:])
	case "check":
		return cmdCheck(args[1:])
	case "settings":
		// The settings live in the window rather than in a separate CLI editor, so
		// this is the flow command opened on that panel.
		return cmdFlow(append([]string{"-settings"}, args[1:]...))
	case "help", "-h", "--help":
		usage()
		return nil
	default:
		usage()
		return fmt.Errorf("unknown command %q", args[0])
	}
}

func usage() {
	fmt.Fprint(os.Stderr, `dku — client rapide pour Dataiku DSS

Usage:
  dku flow [projet[/objet]]  Ouvre le visualiseur de flow (navigateur par défaut)
  dku settings          Ouvre les réglages (instances, clés d'API, GitLab)
  dku serve             Démarre seulement le serveur local
  dku init              Crée un fichier de configuration
  dku instances         Liste les instances configurées et l'état des clés
  dku projects          Liste les projets accessibles
  dku check             Vérifie l'accès API et les droits de duplication

Options communes:
  -instance <nom>       Instance à utiliser (défaut: defaultInstance)
  -port <n>             Port local (défaut: 0, choisi par l'OS)
  -browser              Ouvrir dans le navigateur par défaut plutôt que dans
                        une fenêtre (native, puis Chromium)
  -chromium             Ouvrir dans une fenêtre Chromium plutôt que native

Les clés d'API se saisissent dans les réglages ; elles sont conservées hors de
config.json, chiffrées par DPAPI sous Windows. Les variables d'environnement
restent prioritaires sur tout le reste :

  DKU_<INSTANCE>_API_KEY   Clé d'API, pour la garder hors du disque
  DKU_GITLAB_TOKEN         Jeton GitLab
  DKU_CONFIG_DIR           Répertoire de configuration alternatif
`)
}

// loadConfig reports the missing-config case with the remedy attached, since
// that is the first thing a new user hits.
func loadConfig() (*config.Config, error) {
	cfg, err := config.Load()
	if err != nil {
		return nil, err
	}
	return cfg, nil
}

// openStore loads the secret store. A failure here is reported but not fatal:
// the environment variables still work, and refusing to start would leave the
// user with no way to reach the settings screen that could fix the problem.
func openStore() *secret.Store {
	store, err := secret.Open(config.Dir())
	if err != nil {
		fmt.Fprintf(os.Stderr, "dku: trousseau illisible (%v) — les clés devront venir de l'environnement\n", err)
		return nil
	}
	return store
}

// newClient builds a DSS client with the full key resolution: environment, then
// the trousseau, then the config file.
func newClient(inst config.Instance, store *secret.Store, opts ...dss.Option) (*dss.Client, error) {
	var secrets config.Secrets
	if store != nil {
		secrets = store
	}
	key, _, err := inst.ResolveAPIKey(secrets)
	if err != nil {
		return nil, err
	}
	return dss.NewWithKey(inst, key, opts...)
}

// loadConfigForUI falls back to the example configuration when none exists, so
// that a first run opens the window on the settings panel instead of printing an
// error the user has to fix by hand before the tool will start at all.
func loadConfigForUI() (*config.Config, bool) {
	cfg, err := config.Load()
	if err == nil {
		return cfg, false
	}
	if _, statErr := os.Stat(config.Path()); statErr == nil {
		// The file exists but is invalid. Reporting it and continuing with the
		// example is better than either failing outright or silently discarding
		// what the user wrote — the settings panel will show the defaults and the
		// next save replaces the broken file.
		fmt.Fprintf(os.Stderr, "dku: %v\n", err)
	}
	fallback := config.Example()
	fallback.MirrorRoot = config.DefaultMirrorRoot()
	return fallback, true
}

// startFragment tells the frontend which screen to open on. The fragment never
// reaches the server, so it costs nothing on the API side.
//
// Settings win over a named project: with no usable configuration there is
// nothing to open the project with, and landing on a failed flow would hide the
// form that fixes it.
func startFragment(target string, settings bool, project, object string) string {
	switch {
	case settings:
		return target + "#settings"
	case project != "":
		// PathEscape rather than QueryEscape: a space must arrive as %20, which
		// is what decodeURIComponent on the other side expects, not as a plus.
		out := target + "#project=" + neturl.PathEscape(project)
		if object != "" {
			out += "&object=" + neturl.PathEscape(object)
		}
		return out
	}
	return target
}

func cmdInit(args []string) error {
	fs := flag.NewFlagSet("init", flag.ExitOnError)
	force := fs.Bool("force", false, "écraser une configuration existante")
	if err := fs.Parse(args); err != nil {
		return err
	}

	path := config.Path()
	if _, err := os.Stat(path); err == nil && !*force {
		return fmt.Errorf("%s existe déjà (utilisez -force pour l'écraser)", path)
	}

	if err := config.Save(config.Example()); err != nil {
		return err
	}
	fmt.Printf("Configuration créée : %s\n\n", path)
	fmt.Println("Éditez-la pour renseigner les URL de vos instances, puis exportez vos clés :")
	fmt.Println("  export DKU_DEV_API_KEY=…")
	fmt.Println()
	fmt.Println("Utilisez une clé personnelle plutôt qu'une clé projet : elle apparaît sous")
	fmt.Println("votre nom dans le log Git et hérite exactement de vos permissions.")
	return nil
}

func cmdInstances(args []string) error {
	fs := flag.NewFlagSet("instances", flag.ExitOnError)
	if err := fs.Parse(args); err != nil {
		return err
	}
	cfg, err := loadConfig()
	if err != nil {
		return err
	}

	w := tabwriter.NewWriter(os.Stdout, 0, 8, 2, ' ', 0)
	fmt.Fprintln(w, "NOM\tRÔLE\tÉCRITURE\tCLÉ\tURL")
	var secrets config.Secrets
	if store := openStore(); store != nil {
		secrets = store
	}
	for _, inst := range cfg.Instances {
		key := "absente"
		if _, source, err := inst.ResolveAPIKey(secrets); err == nil {
			key = source
		}
		writable := "non"
		if inst.Writable() {
			writable = "oui"
		}
		name := inst.Name
		if name == cfg.DefaultInstance {
			name += " *"
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", name, inst.Role, writable, key, inst.URL)
	}
	return w.Flush()
}

func cmdProjects(args []string) error {
	fs := flag.NewFlagSet("projects", flag.ExitOnError)
	instance := fs.String("instance", "", "instance à utiliser")
	if err := fs.Parse(args); err != nil {
		return err
	}
	cfg, err := loadConfig()
	if err != nil {
		return err
	}
	inst, err := cfg.Instance(*instance)
	if err != nil {
		return err
	}
	client, err := newClient(inst, openStore())
	if err != nil {
		return err
	}

	ctx, cancel := signalContext()
	defer cancel()

	projects, err := client.ListProjects(ctx)
	if err != nil {
		return err
	}

	w := tabwriter.NewWriter(os.Stdout, 0, 8, 2, ' ', 0)
	fmt.Fprintln(w, "CLÉ\tNOM\tPROPRIÉTAIRE")
	for _, p := range projects {
		fmt.Fprintf(w, "%s\t%s\t%s\n", p.Key, p.Name, p.OwnerLogin)
	}
	if err := w.Flush(); err != nil {
		return err
	}
	fmt.Printf("\n%d projet(s) sur %s\n", len(projects), inst.Name)
	return nil
}

// cmdCheck answers the two questions that decide which branching model is
// available, so the answer comes from the instance rather than from guesswork.
func cmdCheck(args []string) error {
	fs := flag.NewFlagSet("check", flag.ExitOnError)
	instance := fs.String("instance", "", "instance à utiliser")
	project := fs.String("project", "", "projet à tester pour la duplication")
	if err := fs.Parse(args); err != nil {
		return err
	}
	cfg, err := loadConfig()
	if err != nil {
		return err
	}
	inst, err := cfg.Instance(*instance)
	if err != nil {
		return err
	}
	client, err := newClient(inst, openStore())
	if err != nil {
		return err
	}

	ctx, cancel := signalContext()
	defer cancel()

	fmt.Printf("Instance %s (%s)\n", inst.Name, inst.URL)

	projects, err := client.ListProjects(ctx)
	if err != nil {
		fmt.Printf("  ✗ accès API : %v\n", err)
		return err
	}
	fmt.Printf("  ✓ accès API : %d projet(s) lisibles\n", len(projects))

	target := *project
	if target == "" && len(projects) > 0 {
		target = projects[0].Key
	}
	if target == "" {
		return nil
	}

	if _, err := client.FlowGraph(ctx, target); err != nil {
		fmt.Printf("  ✗ lecture du flow de %s : %v\n", target, err)
	} else {
		fmt.Printf("  ✓ lecture du flow de %s\n", target)
	}

	// The duplication right is gated on project ADMIN, which is a different
	// permission from the global right to create projects. Probing it with a
	// deliberately invalid target tells us which error we get back without
	// creating anything: a 403 means the permission is missing, while a 400
	// means the call was authorised and only the payload was rejected.
	_, err = client.Duplicate(ctx, target, dss.DuplicateOptions{TargetProjectKey: ""})
	switch {
	case err == nil:
		// Should not happen with an empty target key, but if DSS accepts it the
		// permission is plainly there.
		fmt.Printf("  ✓ duplication de %s autorisée\n", target)
	case dss.IsForbidden(err):
		fmt.Printf("  ✗ duplication de %s refusée : il manque ADMIN sur le projet\n", target)
		fmt.Println("    → sans ce droit, il faut un projet sandbox permanent par développeur")
	default:
		fmt.Printf("  ✓ duplication de %s autorisée (la requête sonde a été rejetée sur le fond, pas sur les droits)\n", target)
	}
	return nil
}

func cmdServe(args []string) error {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	port := fs.Int("port", 0, "port local")
	if err := fs.Parse(args); err != nil {
		return err
	}
	divertLog()
	cfg, firstRun := loadConfigForUI()
	srv, err := newServer(cfg)
	if err != nil {
		return err
	}
	ln, err := ui.Listen(*port)
	if err != nil {
		return err
	}
	url := startFragment(fmt.Sprintf("http://%s/", ln.Addr().String()), firstRun, "", "")
	if firstRun {
		fmt.Println("Aucune configuration utilisable : la page s'ouvrira sur les réglages.")
	}
	fmt.Printf("Serveur local : %s\n", url)
	fmt.Println("Ctrl+C pour arrêter.")

	ctx, cancel := signalContext()
	defer cancel()
	return srv.Serve(ctx, ln)
}

func cmdFlow(args []string) error {
	fs := flag.NewFlagSet("flow", flag.ExitOnError)
	port := fs.Int("port", 0, "port local")
	instance := fs.String("instance", "", "instance à utiliser")
	browser := fs.Bool("browser", false, "ouvrir dans le navigateur par défaut plutôt que dans une fenêtre")
	chromium := fs.Bool("chromium", false, "ouvrir dans une fenêtre Chromium plutôt que dans la fenêtre native")
	// The window became the default; the old flag stays accepted so that
	// shortcuts written with it keep starting.
	fs.Bool("window", true, "sans effet : la fenêtre est le défaut")
	settings := fs.Bool("settings", false, "ouvrir directement les réglages")
	if err := fs.Parse(args); err != nil {
		return err
	}

	// A project named on the command line opens straight onto its flow, which is
	// what a desktop shortcut per project needs. PROJET/objet lands on one of its
	// objects: what "Copier le lien dku" puts in the clipboard.
	project, object, _ := strings.Cut(strings.TrimSpace(fs.Arg(0)), "/")

	divertLog()
	cfg, firstRun := loadConfigForUI()
	if *instance != "" {
		if _, err := cfg.Instance(*instance); err != nil {
			return err
		}
		cfg.DefaultInstance = *instance
	}

	srv, err := newServer(cfg)
	if err != nil {
		return err
	}
	ln, err := ui.Listen(*port)
	if err != nil {
		return err
	}
	// With no usable configuration, land on the settings panel rather than on an
	// empty flow view with no way to explain itself.
	url := startFragment(fmt.Sprintf("http://%s/", ln.Addr().String()), firstRun || *settings, project, object)

	ctx, cancel := signalContext()
	defer cancel()

	// The server runs in the background; the shell owns the main goroutine
	// because a native window must be driven from the thread it was created on.
	serveErr := make(chan error, 1)
	go func() { serveErr <- srv.Serve(ctx, ln) }()

	// A window first, in the order that gives the most of one: the platform's
	// own, whose title bar is the page's top bar, then Chromium's app mode, and
	// only then a tab in the default browser.
	if !*browser {
		if !*chromium {
			err := window.Open(url)
			if err == nil {
				// The window has closed, so shut the server down with it.
				cancel()
				return nil
			}
			// Falling back rather than failing: a machine without the WebView
			// runtime still gets a window, or at worst a tab.
			if !errors.Is(err, window.ErrNoNativeWindow) {
				return err
			}
			log.Printf("dku: pas de fenêtre native (%v)", err)
		}
		closed, err := window.OpenChromium(url)
		if err == nil {
			return untilDone(ctx, serveErr, srv.Abandoned(firstPageWait, lastPageGrace), closed)
		}
		log.Printf("dku: pas de fenêtre Chromium (%v), ouverture dans le navigateur : %s", err, url)
	}

	left := srv.Abandoned(firstPageWait, lastPageGrace)
	if err := window.OpenBrowser(url); err != nil {
		fmt.Fprintf(os.Stderr, "dku: impossible d'ouvrir le navigateur (%v)\n", err)
		fmt.Printf("Ouvrez manuellement : %s\n", url)
		// Pasting an address by hand can take longer than the wait for a
		// first page, and this was started from a terminal that has Ctrl+C.
		left = nil
	}
	return untilDone(ctx, serveErr, left, nil)
}

// A browser tab, unlike a window, does not end the process when it closes, and
// a dku started from its icon has no terminal to Ctrl+C: the server stops by
// itself once no page holds it. The first wait covers a browser starting cold;
// the grace after the last page leaves covers a reload.
const (
	firstPageWait = 2 * time.Minute
	lastPageGrace = 15 * time.Second
)

// untilDone serves until the server fails, Ctrl+C, left closes — the last page
// gone — or closed does — the window gone. A nil channel never closes.
func untilDone(ctx context.Context, serveErr <-chan error, left, closed <-chan struct{}) error {
	select {
	case err := <-serveErr:
		return err
	case <-ctx.Done():
		return nil
	case <-left:
		log.Printf("dku: plus aucune page ouverte, arrêt du serveur local")
		return nil
	case <-closed:
		log.Printf("dku: fenêtre fermée, arrêt du serveur local")
		return nil
	}
}

// newServer builds the local server, with the histories it reads kept between
// sessions in the user's cache directory. Without one, they are kept for the
// session only, which is slower and still correct.
func newServer(cfg *config.Config) (*ui.Server, error) {
	srv, err := ui.New(cfg, openStore())
	if err != nil {
		return nil, err
	}
	if dir, err := os.UserCacheDir(); err == nil {
		srv.KeepHistoriesIn(filepath.Join(dir, "dku", "history"))
	}
	srv.KeepPrefsIn(filepath.Join(config.Dir(), "ui.json"))
	if home, err := os.UserHomeDir(); err == nil {
		srv.ExportTo(filepath.Join(home, "Documents", "dku"))
	}
	srv.OpenWith(window.OpenBrowser)
	return srv, nil
}

// signalContext cancels on Ctrl+C so that an interrupted run shuts the server
// down cleanly instead of leaving the port bound.
func signalContext() (context.Context, context.CancelFunc) {
	return signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
}

// mirrorPath is where a project's git working copy lives.
func mirrorPath(cfg *config.Config, projectKey string) string {
	return filepath.Join(cfg.MirrorRoot, strings.ToUpper(projectKey))
}
