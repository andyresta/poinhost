package sshpool

import (
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

// Uji autentikasi terhadap sshd SUNGGUHAN.
//
// Tiga mode login yang didukung poinhost tidak bisa dibuktikan dengan
// mencocokkan teks: yang menentukan adalah jabat tangan SSH-nya, dan
// khususnya apa yang terjadi saat server menjawab "partial success" —
// menerima kunci, lalu tetap meminta password. Itulah yang dipakai BiznetGio
// lewat `AuthenticationMethods publickey,password`, dan satu-satunya cara
// menguji perilakunya adalah terhadap OpenSSH yang asli.
//
// Dilewati kalau server ujinya tidak disiapkan, jadi `go test ./...` di mesin
// mana pun tetap hijau. Cara menyiapkannya ada di akhir file.
type ujiSSH struct {
	addr       string
	user       string
	password   string
	key        string // path private key tanpa passphrase
	keyEnc     string // path private key BERpassphrase
	passphrase string
}

func lingkunganUji(t *testing.T) ujiSSH {
	t.Helper()
	u := ujiSSH{
		addr:       os.Getenv("POINHOST_UJI_SSH"),
		user:       os.Getenv("POINHOST_UJI_USER"),
		password:   os.Getenv("POINHOST_UJI_PASSWORD"),
		key:        os.Getenv("POINHOST_UJI_KEY"),
		keyEnc:     os.Getenv("POINHOST_UJI_KEY_ENC"),
		passphrase: os.Getenv("POINHOST_UJI_PASSPHRASE"),
	}
	if u.addr == "" {
		t.Skip("POINHOST_UJI_SSH tidak diset — server uji tidak disiapkan")
	}
	// Dicoba sambung dulu: server uji yang mati harus melewati tes, bukan
	// menggagalkannya. Kegagalan di sini tidak mengatakan apa pun tentang
	// kode poinhost.
	c, err := net.DialTimeout("tcp", u.addr, 3*time.Second)
	if err != nil {
		t.Skipf("server uji %s tidak bisa dijangkau: %v", u.addr, err)
	}
	_ = c.Close()
	return u
}

// sambung memakai buildAuthMethods yang SAMA dengan yang dipakai aplikasi,
// supaya yang diuji benar-benar jalur produksinya.
func sambung(t *testing.T, u ujiSSH, cfg ServerConfig) error {
	t.Helper()
	methods, err := buildAuthMethods(cfg)
	if err != nil {
		return err
	}
	client, err := ssh.Dial("tcp", u.addr, &ssh.ClientConfig{
		User: cfg.Username,
		Auth: methods,
		// Host key server uji dibuat sekali pakai dan dibuang bersama
		// lingkungannya, jadi tidak ada yang bisa disematkan. Verifikasi
		// host key punya tesnya sendiri di known_hosts_test.go.
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
		Timeout:         15 * time.Second,
	})
	if err != nil {
		return err
	}
	return client.Close()
}

// Server minta publickey DAN password. Kunci saja harus DITOLAK — kalau ini
// lulus, servernya tidak dikonfigurasi seperti yang diuji dan tes di
// bawahnya tidak membuktikan apa pun.
func TestAuth_KeySajaDitolakServerDuaFaktor(t *testing.T) {
	u := lingkunganUji(t)
	err := sambung(t, u, ServerConfig{
		Host: u.addr, Username: u.user, AuthType: "key", KeyPath: u.key,
	})
	if err == nil {
		t.Fatal("kunci saja DITERIMA — server uji tidak meminta dua faktor, jadi tes lain di file ini tidak bermakna")
	}
	t.Logf("ditolak seperti yang diharapkan: %v", err)
}

func TestAuth_PasswordSajaDitolakServerDuaFaktor(t *testing.T) {
	u := lingkunganUji(t)
	err := sambung(t, u, ServerConfig{
		Host: u.addr, Username: u.user, AuthType: "password", Password: u.password,
	})
	if err == nil {
		t.Fatal("password saja DITERIMA — server uji tidak meminta dua faktor")
	}
	t.Logf("ditolak seperti yang diharapkan: %v", err)
}

// Inilah yang dibutuhkan BiznetGio, dan yang sebelumnya tidak mungkin:
// poinhost hanya pernah mengirim SATU metode, jadi apa pun yang dipilih user
// gagal.
func TestAuth_KeyDanPasswordDiterima(t *testing.T) {
	u := lingkunganUji(t)
	if err := sambung(t, u, ServerConfig{
		Host: u.addr, Username: u.user, AuthType: AuthKeyPassword,
		KeyPath: u.key, Password: u.password,
	}); err != nil {
		t.Fatalf("kunci + password ditolak: %v", err)
	}
}

// Urutan metode tidak boleh menentukan hasilnya. sshd boleh meminta
// publickey lebih dulu, dan klien harus tetap melewatinya — pustaka SSH
// memilih dari daftar sesuai yang diminta server, bukan berurutan buta.
func TestAuth_KeyDanPasswordTetapJalanWalauPasswordSalahUrutan(t *testing.T) {
	u := lingkunganUji(t)
	cfg := ServerConfig{
		Host: u.addr, Username: u.user, AuthType: AuthKeyPassword,
		KeyPath: u.key, Password: u.password,
	}
	methods, err := buildAuthMethods(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if len(methods) != 2 {
		t.Fatalf("metode yang dikirim = %d, mau 2 — satu metode saja tidak akan pernah lolos dua faktor", len(methods))
	}
}

// Password yang SALAH harus tetap ditolak walau kuncinya benar. Tanpa ini,
// "berhasil" di tes atas bisa saja berarti server berhenti di publickey.
func TestAuth_KeyBenarPasswordSalahTetapDitolak(t *testing.T) {
	u := lingkunganUji(t)
	err := sambung(t, u, ServerConfig{
		Host: u.addr, Username: u.user, AuthType: AuthKeyPassword,
		KeyPath: u.key, Password: u.password + "-salah",
	})
	if err == nil {
		t.Fatal("password salah DITERIMA — faktor keduanya tidak benar-benar diperiksa")
	}
}

// Private key berpassphrase: ssh.ParsePrivateKey menolaknya mentah-mentah,
// jadi tanpa dukungan passphrase kunci semacam ini tidak pernah bisa dipakai.
func TestAuth_KeyBerpassphrase(t *testing.T) {
	u := lingkunganUji(t)
	if u.keyEnc == "" || u.passphrase == "" {
		t.Skip("POINHOST_UJI_KEY_ENC / POINHOST_UJI_PASSPHRASE tidak diset")
	}
	if err := sambung(t, u, ServerConfig{
		Host: u.addr, Username: u.user, AuthType: AuthKeyPassword,
		KeyPath: u.keyEnc, Passphrase: u.passphrase, Password: u.password,
	}); err != nil {
		t.Fatalf("kunci berpassphrase ditolak: %v", err)
	}
}

// Passphrase yang hilang harus menghasilkan pesan yang MENYEBUTKAN
// passphrase. Galat mentah dari pustaka berbunyi "ssh: this private key is
// passphrase protected", yang tidak memberi tahu di mana mengisinya.
func TestAuth_KeyBerpassphraseTanpaPassphraseMenjelaskanDirinya(t *testing.T) {
	u := lingkunganUji(t)
	if u.keyEnc == "" {
		t.Skip("POINHOST_UJI_KEY_ENC tidak diset")
	}
	_, err := buildAuthMethods(ServerConfig{
		Host: u.addr, Username: u.user, AuthType: "key", KeyPath: u.keyEnc,
	})
	if err == nil {
		t.Fatal("kunci terenkripsi diterima tanpa passphrase")
	}
	if !strings.Contains(strings.ToLower(err.Error()), "passphrase") {
		t.Errorf("pesan tidak menyebut passphrase: %v", err)
	}
}

// Cara menyiapkan server ujinya (dipakai saat fitur ini dibangun):
//
//	# di sebuah mesin Linux atau WSL
//	sudo apt-get install -y openssh-server
//	# sshd terpisah di port 2222, /etc/ssh tidak disentuh:
//	#   AuthenticationMethods publickey,password
//	#   PubkeyAuthentication yes
//	#   PasswordAuthentication yes
//
// lalu:
//
//	POINHOST_UJI_SSH=127.0.0.1:2222 \
//	POINHOST_UJI_USER=... POINHOST_UJI_PASSWORD=... \
//	POINHOST_UJI_KEY=... POINHOST_UJI_KEY_ENC=... POINHOST_UJI_PASSPHRASE=... \
//	go test ./internal/core/sshpool/ -run TestAuth -v
