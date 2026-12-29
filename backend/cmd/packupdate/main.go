package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"phishguard/internal/updater"
	"phishguard/internal/version"
)

func main() {
	genKey := flag.Bool("gen-key", false, "generate a new Ed25519 signing keypair")
	privOut := flag.String("priv-out", "update-signing.key", "output path for generated private key (with -gen-key)")
	pubOut := flag.String("pub-out", "update-signing.pub", "output path for generated public key (with -gen-key)")

	verifyPath := flag.String("verify", "", "verify an existing .pgupdate package")
	pubKeyArg := flag.String("pub-key", "", "Ed25519 public key (file path or base64/hex string)")

	binPath := flag.String("binary", "", "path to compiled phishguard executable to pack")
	verStr := flag.String("version", "", "release semver (defaults to root VERSION / embedded version)")
	targetOS := flag.String("os", "", "target GOOS (windows / linux / darwin)")
	targetArch := flag.String("arch", "", "target GOARCH (amd64 / arm64)")
	minVer := flag.String("min-version", "", "optional minimum compatible current version")
	commit := flag.String("commit", "", "optional git commit hash")
	notes := flag.String("notes", "", "inline release notes")
	notesFile := flag.String("notes-file", "", "path to UTF-8 release notes file")
	privKeyArg := flag.String("priv-key", "", "Ed25519 private key (file path, base64/hex string, or PHISHGUARD_UPDATE_PRIVKEY env)")
	outPath := flag.String("out", "", "output .pgupdate package path")
	flag.Parse()

	if *genKey {
		pub, priv, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			fatalf("generate keypair: %v", err)
		}
		pubB64 := base64.StdEncoding.EncodeToString(pub)
		privB64 := base64.StdEncoding.EncodeToString(priv)
		if err := os.WriteFile(*privOut, []byte(privB64+"\n"), 0o600); err != nil {
			fatalf("write private key: %v", err)
		}
		if err := os.WriteFile(*pubOut, []byte(pubB64+"\n"), 0o644); err != nil {
			fatalf("write public key: %v", err)
		}
		fmt.Printf("Private key saved: %s (keep secret, never commit to git)\n", *privOut)
		fmt.Printf("Public key saved:  %s\n", *pubOut)
		fmt.Printf("Public key (base64): %s\n", pubB64)
		fmt.Printf("Fingerprint: %s\n", updater.PublicKeyFingerprint(pub))
		fmt.Printf("Embed at build time with:\n  -ldflags \"-X phishguard/internal/updater.PublicKeyBase64=%s\"\n", pubB64)
		return
	}

	if *verifyPath != "" {
		rawPub := readKeyOrLiteral(*pubKeyArg, "PHISHGUARD_UPDATE_PUBKEY")
		pk, err := updater.ParsePublicKey(rawPub)
		if err != nil {
			fatalf("parse public key: %v", err)
		}
		m, err := updater.VerifyPackageFile(*verifyPath, pk)
		if err != nil {
			fatalf("verification FAILED: %v", err)
		}
		fmt.Printf("OK: %s verified (%s, %s/%s, %d bytes, sha256=%s)\n",
			*verifyPath, m.Version, m.OS, m.Arch, m.BinarySize, m.BinarySHA256)
		return
	}

	if strings.TrimSpace(*binPath) == "" {
		flag.Usage()
		os.Exit(2)
	}
	rawPriv := readKeyOrLiteral(*privKeyArg, "PHISHGUARD_UPDATE_PRIVKEY")
	priv, err := updater.ParsePrivateKey(rawPriv)
	if err != nil {
		fatalf("load private key (-priv-key or PHISHGUARD_UPDATE_PRIVKEY): %v", err)
	}

	ver := strings.TrimSpace(*verStr)
	if ver == "" {
		ver = version.Version
	}
	goos := strings.TrimSpace(*targetOS)
	goarch := strings.TrimSpace(*targetArch)
	if goos == "" || goarch == "" {
		defOS, defArch := updater.TargetOSArch()
		if goos == "" {
			goos = defOS
		}
		if goarch == "" {
			goarch = defArch
		}
	}
	relNotes := strings.TrimSpace(*notes)
	if relNotes == "" && strings.TrimSpace(*notesFile) != "" {
		b, err := os.ReadFile(*notesFile)
		if err != nil {
			fatalf("read notes file: %v", err)
		}
		relNotes = strings.TrimSpace(string(b))
	}
	out := strings.TrimSpace(*outPath)
	if out == "" {
		out = filepath.Join(filepath.Dir(*binPath), fmt.Sprintf("phishguard-%s-%s-%s.pgupdate", version.Normalize(ver), goos, goarch))
	}

	m, err := updater.PackPackage(*binPath, updater.Manifest{
		Version:    ver,
		OS:         goos,
		Arch:       goarch,
		MinVersion: strings.TrimSpace(*minVer),
		Commit:     strings.TrimSpace(*commit),
		Notes:      relNotes,
	}, priv, out)
	if err != nil {
		fatalf("pack update: %v", err)
	}
	pub := priv.Public().(ed25519.PublicKey)
	fmt.Printf("Packed offline update: %s\n", out)
	fmt.Printf("  Version:     %s (%s/%s)\n", m.Version, m.OS, m.Arch)
	fmt.Printf("  SHA-256:     %s\n", m.BinarySHA256)
	fmt.Printf("  Binary size: %d bytes\n", m.BinarySize)
	fmt.Printf("  Key FP:      %s\n", updater.PublicKeyFingerprint(pub))
}

func readKeyOrLiteral(arg, envName string) string {
	val := strings.TrimSpace(arg)
	if val == "" {
		val = strings.TrimSpace(os.Getenv(envName))
	}
	if val == "" {
		return ""
	}
	if info, err := os.Stat(val); err == nil && !info.IsDir() {
		if b, err := os.ReadFile(val); err == nil {
			return strings.TrimSpace(string(b))
		}
	}
	return val
}

func fatalf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "packupdate: "+format+"\n", args...)
	os.Exit(1)
}
