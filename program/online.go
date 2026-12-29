package main

import (
	"context"
	"crypto/ed25519"
	"crypto/hkdf"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"
)

// Versions from the internet. tools/release.ps1 publishes a finished version among
// the releases of the project on GitHub, and every computer can get it there by
// itself, whether or not the other one is running.
//
// The place is public and the program runs as administrator, so where a program
// came from proves nothing. The note that describes it is signed with a key made
// from the secret in the config, and the note holds the checksum of the program.
// Whoever has that secret can control this computer anyway, so nothing new has
// to be kept or trusted. The program only asks for files there. It says nothing
// about the computer or the person.

const (
	onlineHome = "https://github.com/Munja02102/crosshare/releases/"
	onlineNote = "latest/download/izdanje.json"

	onlineFirst = 10 * time.Second // after the start
	onlineEvery = 30 * time.Minute
	onlineRetry = 5 * time.Minute // when it could not be reached
	onlineStall = 30 * time.Second

	maxNote    = 2 << 20
	maxProgram = 64 << 20
)

// posted is the file onlineNote: a program in JSON, and its signature.
type posted struct {
	Note []byte `json:"note"`
	Sig  []byte `json:"sig"`
}

func releaseKey(secret string) (ed25519.PrivateKey, error) {
	seed, err := hkdf.Key(sha256.New, []byte(secret), nil, "crosshare release v1", ed25519.SeedSize)
	if err != nil {
		return nil, err
	}
	return ed25519.NewKeyFromSeed(seed), nil
}

// file is where the program lies there. It is another place for every version, so
// a note never meets the program of a different one.
func (p program) file() string { return "download/v" + p.Version + "/crosshare.exe" }

type online struct {
	home   string
	key    ed25519.PublicKey
	client *http.Client
}

func newOnline(home, secret string) (*online, error) {
	k, err := releaseKey(secret)
	if err != nil {
		return nil, err
	}
	return &online{home: home, key: k.Public().(ed25519.PublicKey), client: &http.Client{}}, nil
}

var (
	errNoRelease = errors.New("na GitHub-u još nema objavljene verzije")
	errOffline   = errors.New("GitHub nije dostupan, proveri internet")
	errStranger  = errors.New("verzija na GitHub-u nije potpisana vašim ključem")
)

func (o *online) get(ctx context.Context, name, tag string) (*http.Response, error) {
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, o.home+name, nil)
	if err != nil {
		return nil, err
	}
	r.Header.Set("User-Agent", "CrosShare")
	if tag != "" {
		r.Header.Set("If-None-Match", tag)
	}
	a, err := o.client.Do(r)
	if err != nil {
		return nil, errOffline
	}
	switch a.StatusCode {
	case http.StatusOK, http.StatusNotModified:
		return a, nil
	case http.StatusNotFound:
		err = errNoRelease
	default:
		err = fmt.Errorf("GitHub je odgovorio sa greškom %d", a.StatusCode)
	}
	a.Body.Close()
	return nil, err
}

// look reads which version lies there. tag stands for the note that was read the
// last time; if it comes back the same, nothing has changed and p is empty.
func (o *online) look(ctx context.Context, tag string) (p program, now string, err error) {
	a, err := o.get(ctx, onlineNote, tag)
	if err != nil {
		return p, tag, err
	}
	defer a.Body.Close()
	if a.StatusCode == http.StatusNotModified {
		return p, tag, nil
	}
	b, err := io.ReadAll(io.LimitReader(a.Body, maxNote))
	if err != nil {
		return p, tag, errOffline
	}
	if p, err = readPosted(b, o.key); err != nil {
		return p, tag, err
	}
	return p, a.Header.Get("ETag"), nil
}

func readPosted(b []byte, key ed25519.PublicKey) (p program, err error) {
	var n posted
	if json.Unmarshal(b, &n) != nil || !ed25519.Verify(key, n.Note, n.Sig) {
		return program{}, errStranger
	}
	if err := json.Unmarshal(n.Note, &p); err != nil || p.Build <= 0 || p.Size <= 0 || p.Size > maxProgram {
		return program{}, errors.New("opis verzije na GitHub-u nije ispravan")
	}
	return p, nil
}

// fetch gets the program itself. moved hears how much of it is here, from 0 to 1.
func (o *online) fetch(p program, moved func(part float64)) ([]byte, error) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stall := time.AfterFunc(onlineStall, cancel) // a slow connection is fine, a dead one is not
	defer stall.Stop()
	a, err := o.get(ctx, p.file(), "")
	if errors.Is(err, errNoRelease) {
		return nil, errors.New("program za ovu verziju još nije na GitHub-u, probaj ponovo za nekoliko minuta")
	}
	if err != nil {
		return nil, err
	}
	defer a.Body.Close()
	image := make([]byte, 0, p.Size+1)
	for {
		n, err := a.Body.Read(image[len(image):min(cap(image), len(image)+64<<10)])
		image = image[:len(image)+n]
		if n > 0 {
			stall.Reset(onlineStall)
			moved(min(float64(len(image))/float64(p.Size), 1))
		}
		if err == io.EOF || int64(len(image)) > p.Size {
			return image, nil // its checksum is still to be compared
		}
		if err != nil {
			return nil, errors.New("internet je prekinut tokom preuzimanja")
		}
	}
}

// signTo writes the note about this program for GitHub.
func signTo(path, config string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	p, err := thisProgram(exe)
	if err != nil {
		return err
	}
	if p.Build == 0 {
		return errUnfinished
	}
	c, err := readConfig(config)
	if err != nil {
		return err
	}
	b, err := signProgram(p, c.Key)
	if err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o644)
}

func signProgram(p program, secret string) ([]byte, error) {
	k, err := releaseKey(secret)
	if err != nil {
		return nil, err
	}
	note, err := json.Marshal(p)
	if err != nil {
		return nil, err
	}
	return json.Marshal(posted{note, ed25519.Sign(k, note)})
}
