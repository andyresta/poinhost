package servers

import (
	"testing"

	"github.com/andyresta/poinhost/internal/core/sshpool"
)

// probeConfig adalah jalur yang dipakai tombol "Tes Koneksi" di form server.
//
// Jabat tangan SSH-nya sendiri diuji di internal/core/sshpool terhadap sshd
// sungguhan; yang diuji di sini adalah perakitannya — kredensial mana yang
// ikut terkirim. Satu field yang tidak diteruskan akan terlihat di layar
// sebagai "password salah" atau "kunci ditolak", bukan sebagai bug perakitan.

// Mode gabungan JUGA memakai password. Pemeriksaan lama hanya menguji
// AuthType == "password", jadi menguji koneksi dari form EDIT tanpa mengetik
// ulang password akan mengirim password kosong — dan gagal di faktor kedua
// dengan pesan yang menyesatkan.
func TestProbeConfig_ModeGabunganMemakaiPasswordTersimpan(t *testing.T) {
	vault := newFakeVault()
	vault.data[vaultKeyForServerPassword("srv-1")] = "rahasia-lama"
	svc := &Service{vault: vault}

	cfg := svc.probeConfig(SaveServerRequest{
		ID: "srv-1", Host: "h", Username: "u",
		AuthType: sshpool.AuthKeyPassword,
		KeyPath:  "/k",
		// Password SENGAJA dikosongkan: itulah yang dikirim form edit.
	})

	if cfg.Password != "rahasia-lama" {
		t.Errorf("password = %q, mau password tersimpan — faktor kedua akan gagal", cfg.Password)
	}
	if cfg.AuthType != sshpool.AuthKeyPassword || cfg.KeyPath != "/k" {
		t.Errorf("mode/kunci tidak diteruskan: %+v", cfg)
	}
}

func TestProbeConfig_PassphraseTersimpanDipakaiUlang(t *testing.T) {
	vault := newFakeVault()
	vault.data[vaultKeyForServerPassphrase("srv-2")] = "frasa-lama"
	svc := &Service{vault: vault}

	cfg := svc.probeConfig(SaveServerRequest{
		ID: "srv-2", Host: "h", Username: "u", AuthType: sshpool.AuthKey, KeyPath: "/k",
	})
	if cfg.Passphrase != "frasa-lama" {
		t.Errorf("passphrase = %q, mau yang tersimpan", cfg.Passphrase)
	}
}

// Yang baru diketik menang atas yang tersimpan — kalau tidak, mengganti
// password lewat form tidak akan pernah bisa diuji sebelum disimpan.
func TestProbeConfig_YangDiketikMenang(t *testing.T) {
	vault := newFakeVault()
	vault.data[vaultKeyForServerPassword("srv-3")] = "lama"
	vault.data[vaultKeyForServerPassphrase("srv-3")] = "frasa-lama"
	svc := &Service{vault: vault}

	cfg := svc.probeConfig(SaveServerRequest{
		ID: "srv-3", Host: "h", Username: "u",
		AuthType: sshpool.AuthKeyPassword,
		Password: "baru", Passphrase: "frasa-baru",
	})
	if cfg.Password != "baru" || cfg.Passphrase != "frasa-baru" {
		t.Errorf("nilai tersimpan menimpa yang baru diketik: %+v", cfg)
	}
}

// Server BARU (tanpa ID) tidak punya apa pun di vault untuk dipakai ulang,
// dan tidak boleh mencoba membacanya dengan ID kosong.
func TestProbeConfig_ServerBaruTidakMembacaVault(t *testing.T) {
	vault := newFakeVault()
	vault.data[vaultKeyForServerPassword("")] = "jangan-terpakai"
	vault.data[vaultKeyForServerPassphrase("")] = "jangan-terpakai"
	svc := &Service{vault: vault}

	cfg := svc.probeConfig(SaveServerRequest{
		Host: "h", Username: "u", AuthType: sshpool.AuthKeyPassword,
	})
	if cfg.Password != "" || cfg.Passphrase != "" {
		t.Errorf("server baru memungut kredensial dari vault: %+v", cfg)
	}
}

// Password dan passphrase disimpan di KUNCI VAULT YANG BERBEDA. Kalau
// keduanya berbagi satu kunci, mode gabungan dengan kunci berpassphrase akan
// membuat yang satu menimpa yang lain — dan servernya jadi tidak bisa
// disambungi sama sekali.
func TestKunciVault_PasswordDanPassphraseTerpisah(t *testing.T) {
	if vaultKeyForServerPassword("x") == vaultKeyForServerPassphrase("x") {
		t.Fatal("password dan passphrase memakai kunci vault yang sama")
	}
	// Dan tidak boleh ada yang jadi awalan yang lain, supaya tidak ada
	// penyimpanan yang mencocokkan secara prefiks ikut tertukar.
	a, b := vaultKeyForServerPassword("x"), vaultKeyForServerPassphrase("x")
	if len(a) < len(b) && b[:len(a)] == a {
		t.Errorf("kunci %q adalah awalan dari %q", a, b)
	}
}
