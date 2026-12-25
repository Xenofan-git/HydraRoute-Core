package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"os/user"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	"hydraroute.local/core/internal/api"
	"hydraroute.local/core/internal/geodata"
	"hydraroute.local/core/internal/panelauth"
	"hydraroute.local/core/internal/panelupdate"
	hrruntime "hydraroute.local/core/internal/runtime"
	"hydraroute.local/core/internal/tproxy"
)

func main() {
	listen := flag.String("listen", "127.0.0.1:17890", "loopback API listen address")
	xray := flag.String("xray", "", "absolute path to staged Xray executable")
	config := flag.String("config", "", "absolute path for generated Xray config")
	stateDir := flag.String("state-dir", "/var/lib/hydraroute/state", "private directory for encrypted profiles and profile selections")
	restoreConfig := flag.Bool("restore-config", true, "validate and restore the last prepared config on startup (does not start Xray)")
	autoStart := flag.Bool("autostart", false, "start Xray after a saved config has been restored")
	refreshInterval := flag.Duration("refresh-interval", 0, "automatic profile refresh interval; 0 disables the scheduler")
	retryMin := flag.Duration("retry-min", 30*time.Second, "minimum automatic refresh retry delay")
	retryMax := flag.Duration("retry-max", 15*time.Minute, "maximum automatic refresh retry delay")
	version := flag.Bool("version", false, "print panel version")
	agent := flag.Bool("update-agent", false, "run local privileged update agent")
	tproxyAgent := flag.Bool("tproxy-agent", false, "run local native TProxy helper on its systemd socket")
	nativeTProxy := flag.Bool("native-tproxy", os.Getenv("HRCORE_NATIVE_TPROXY") == "1", "enable access to an installed native TProxy helper")
	containerMode := flag.Bool("container", false, "container deployment; updates are managed by image replacement")
	authInit := flag.Bool("auth-init", false, "initialize administrator password from stdin; existing credentials are never replaced")
	authUser := flag.String("auth-user", "hydraroutecore", "administrator username for auth-init")
	authSecure := flag.Bool("auth-secure-cookie", false, "require HTTPS for session cookies behind a trusted TLS reverse proxy")
	httpsListen := flag.String("https-listen", "", "optional native HTTPS listen IP:port")
	httpsAuthority := flag.String("https-authority", "", "exact HTTPS browser host[:port]")
	httpsCert := flag.String("https-cert", "", "PEM certificate chain")
	httpsKey := flag.String("https-key", "", "PEM private key")
	flag.Parse()
	if *version {
		fmt.Println(panelupdate.Version)
		return
	}
	if *tproxyAgent {
		if *containerMode || *agent {
			fatal(fmt.Errorf("native TProxy helper cannot run in container or update mode"))
		}
		account, err := user.Lookup("hydraroute")
		fatal(err)
		uid, err := strconv.ParseUint(account.Uid, 10, 32)
		fatal(err)
		if uid == 0 || os.Geteuid() != 0 {
			fatal(fmt.Errorf("invalid native TProxy helper identity"))
		}
		controller, err := tproxy.NewController()
		fatal(err)
		listener, err := tproxy.SystemdAgentListener()
		fatal(err)
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		bootCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
		if err := controller.ReconcileBoot(bootCtx); err != nil {
			fmt.Fprintln(os.Stderr, "native TProxy startup:", err)
		}
		cancel()
		fatal(tproxy.ServeAgent(ctx, listener, uint32(uid), controller.Handle))
		return
	}
	if *agent {
		if *containerMode {
			fatal(fmt.Errorf("container mode cannot run the system update agent"))
		}
		fatal(panelupdate.ServeAgent())
		return
	}
	if *authInit {
		fatal(panelauth.Provision(*stateDir, *authUser, os.Stdin))
		fmt.Println("Administrator initialized. Restart the Core if it is already running.")
		return
	}
	auth, err := panelauth.New(*stateDir, *authSecure)
	fatal(err)
	https, err := api.NewHTTPSConfig(*httpsListen, *httpsAuthority, *httpsCert, *httpsKey)
	fatal(err)
	if *xray == "" || *config == "" {
		fatal(fmt.Errorf("-xray and -config are required"))
	}
	supervisor, err := hrruntime.NewSupervisor(*xray, *config)
	fatal(err)
	if *refreshInterval < 0 || (*refreshInterval > 0 && *refreshInterval < time.Minute) || *retryMin < 5*time.Second || *retryMax < *retryMin {
		fatal(fmt.Errorf("refresh interval must be zero or at least 1m; retry-min must be at least 5s and retry-max must be >= retry-min"))
	}
	// Recover an interrupted asset switch before validating the saved Xray
	// config or starting any listener. Never recover unrelated asset paths.
	if *autoStart || *restoreConfig {
		recoveredLegacy, legacyErr := geodata.RecoverLegacyStartup(*stateDir, os.Getenv("XRAY_LOCATION_ASSET"), *xray, *config)
		fatal(legacyErr)
		if recoveredLegacy {
			fmt.Fprintln(os.Stderr, "hrapi: recovered previous GeoData asset directory")
		}
		recovered, recoveryErr := geodata.RecoverStartup(filepath.Join(*stateDir, "geodata"), *xray, *config, os.Getenv("XRAY_LOCATION_ASSET"))
		fatal(recoveryErr)
		if recovered {
			fmt.Fprintln(os.Stderr, "hrapi: recovered previous GeoData generation before Xray restore")
		}
	}
	recoveredSubscription, recoveryErr := api.RecoverSubscriptionStartup(*stateDir, *config)
	fatal(recoveryErr)
	if recoveredSubscription {
		fmt.Fprintln(os.Stderr, "hrapi: recovered interrupted subscription transaction before Xray restore")
	}
	if *restoreConfig {
		restoreCtx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		err := supervisor.Restore(restoreCtx)
		cancel()
		fatal(err)
	}
	// The CLI starts Xray before api.Server.Serve; guard this path too.
	// A pending update must never be bypassed by the earlier CLI autostart.
	if *autoStart {
		fatal(geodata.CheckAssetStartupReady(filepath.Join(*stateDir, "geodata"), os.Getenv("XRAY_LOCATION_ASSET")))
	}
	if *autoStart && supervisor.Status().Configured {
		startCtx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		err := supervisor.Start(startCtx)
		cancel()
		fatal(err)
	}
	server := api.NewWithOptions(supervisor, *stateDir, api.Options{NativeTProxy: *nativeTProxy, PanelAuth: auth, HTTPS: https, ContainerMode: *containerMode, RefreshInterval: *refreshInterval, RetryMin: *retryMin, RetryMax: *retryMax, AutoStart: *autoStart})
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	fmt.Fprintf(os.Stderr, "HydraRoute API listening on %s (loopback only)\n", *listen)
	fatal(server.Serve(ctx, *listen))
}
func fatal(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, "hrapi:", err)
		os.Exit(1)
	}
}
