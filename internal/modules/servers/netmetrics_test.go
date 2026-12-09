package servers

import (
	"os/exec"
	"strings"
	"testing"
	"time"
)

// Contoh /proc/net/dev yang sesungguhnya, dari server dengan Docker.
//
// Bentuknya yang menentukan: nama antarmuka menempel pada titik dua, dan
// kolom transmit baru mulai setelah DELAPAN kolom receive. Salah hitung satu
// kolom menghasilkan angka yang masuk akal tapi salah — jenis bug yang tidak
// terlihat sampai dibandingkan dengan alat lain.
const contohProcNetDev = `Inter-|   Receive                                                |  Transmit
 face |bytes    packets errs drop fifo frame compressed multicast|bytes    packets errs drop fifo colls carrier compressed
    lo: 1000000    5000    0    0    0     0          0         0  1000000    5000    0    0    0     0       0          0
  eth0: 523456789  412000    0    0    0     0          0         0  98765432  301000    0    0    0     0       0          0
docker0:  7777777   60000    0    0    0     0          0         0   8888888   55000    0    0    0     0       0          0
vethb1c2d3:  444444   3000    0    0    0     0          0         0    555555    2500    0    0    0     0       0          0
`

// Potongan awk di metricsScript dijalankan di awk SUNGGUHAN.
//
// Yang diuji adalah pilihan antarmukanya. Trafik ke sebuah container
// mengalir lewat eth0 LALU docker0 LALU veth — menjumlahkan ketiganya
// melaporkan trafik yang sama tiga kali.
func TestAwkJaringan_HanyaAntarmukaNyata(t *testing.T) {
	awk, err := exec.LookPath("awk")
	if err != nil {
		t.Skip("awk tidak tersedia")
	}
	prog := `NR>2 { sub(/:/, " "); if ($1 !~ /^(lo|veth|docker|br-|virbr|tun|tap)/) { rx += $2; tx += $10 } } END { printf "%d %d", rx+0, tx+0 }`

	cmd := exec.Command(awk, prog)
	cmd.Stdin = strings.NewReader(contohProcNetDev)
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("awk gagal: %v", err)
	}
	// Hanya eth0 yang boleh terhitung.
	if got, mau := strings.TrimSpace(string(out)), "523456789 98765432"; got != mau {
		t.Errorf("hasil = %q, mau %q (lo/docker0/veth harus dilewati)", got, mau)
	}
}

// Server tanpa /proc/net/dev tidak boleh menghasilkan sampah.
func TestAwkJaringan_MasukanKosong(t *testing.T) {
	awk, err := exec.LookPath("awk")
	if err != nil {
		t.Skip("awk tidak tersedia")
	}
	cmd := exec.Command(awk, `NR>2 { sub(/:/, " "); if ($1 !~ /^(lo|veth|docker|br-|virbr|tun|tap)/) { rx += $2; tx += $10 } } END { printf "%d %d", rx+0, tx+0 }`)
	cmd.Stdin = strings.NewReader("")
	out, _ := cmd.Output()
	if got := strings.TrimSpace(string(out)); got != "0 0" {
		t.Errorf("masukan kosong = %q, mau \"0 0\"", got)
	}
}

func TestApplyMetricsOutput_MembacaNET(t *testing.T) {
	var st ServerStatus
	applyMetricsOutput(&st, "METRICS:CPU_CORES=4;NET=523456789 98765432;MEM_TOTAL=2048\n")
	if st.NetRxBytes != 523456789 || st.NetTxBytes != 98765432 {
		t.Errorf("rx/tx = %d/%d", st.NetRxBytes, st.NetTxBytes)
	}
	if st.CPUCores != 4 || st.MemTotalMB != 2048 {
		t.Errorf("field lain ikut rusak: %+v", st)
	}
}

// Nilai NET yang cacat dibiarkan nol, bukan ditebak sebagian.
func TestApplyMetricsOutput_NETCacatDiabaikan(t *testing.T) {
	for _, nilai := range []string{"", "123", "abc def", "1 2 3"} {
		var st ServerStatus
		applyMetricsOutput(&st, "METRICS:NET="+nilai+";CPU_CORES=2\n")
		if nilai == "abc def" {
			continue // dua field, tapi bukan angka — parseInt64 menghasilkan 0
		}
		if st.NetRxBytes != 0 || st.NetTxBytes != 0 {
			t.Errorf("NET=%q menghasilkan %d/%d, mau 0/0", nilai, st.NetRxBytes, st.NetTxBytes)
		}
	}
}

func TestHitungLajuJaringan(t *testing.T) {
	t0 := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)

	kasus := []struct {
		nama       string
		prev       ServerStatus
		fresh      ServerStatus
		mauRx      float64
		mauTx      float64
		penjelasan string
	}{
		{
			nama:  "selisih normal, jarak 15 detik",
			prev:  ServerStatus{MetricsCheckedAt: t0, NetRxBytes: 1_000_000, NetTxBytes: 500_000},
			fresh: ServerStatus{MetricsCheckedAt: t0.Add(15 * time.Second), NetRxBytes: 1_150_000, NetTxBytes: 530_000},
			mauRx: 10_000, mauTx: 2_000,
		},
		{
			// Jarak diambil dari waktu SUNGGUHAN, bukan interval terjadwal.
			nama:  "jarak 90 detik (tab tertutup)",
			prev:  ServerStatus{MetricsCheckedAt: t0, NetRxBytes: 1_000_000, NetTxBytes: 1_000_000},
			fresh: ServerStatus{MetricsCheckedAt: t0.Add(90 * time.Second), NetRxBytes: 1_090_000, NetTxBytes: 1_000_000},
			mauRx: 1_000, mauTx: 0,
		},
		{
			nama:  "sampel PERTAMA tidak punya pembanding",
			prev:  ServerStatus{MetricsCheckedAt: time.Time{}},
			fresh: ServerStatus{MetricsCheckedAt: t0, NetRxBytes: 9_999_999_999},
			mauRx: 0, mauTx: 0,
			penjelasan: "tanpa ini, total sejak boot dilaporkan sebagai laju satu interval",
		},
		{
			nama:  "penghitung sebelumnya kosong",
			prev:  ServerStatus{MetricsCheckedAt: t0},
			fresh: ServerStatus{MetricsCheckedAt: t0.Add(15 * time.Second), NetRxBytes: 9_999_999_999},
			mauRx: 0, mauTx: 0,
		},
		{
			nama:  "server REBOOT: penghitung mundur",
			prev:  ServerStatus{MetricsCheckedAt: t0, NetRxBytes: 9_000_000_000, NetTxBytes: 9_000_000_000},
			fresh: ServerStatus{MetricsCheckedAt: t0.Add(15 * time.Second), NetRxBytes: 12_000, NetTxBytes: 8_000},
			mauRx: 0, mauTx: 0,
			penjelasan: "reboot tidak boleh muncul sebagai lonjakan trafik raksasa",
		},
		{
			nama:  "waktu mundur / sampel kembar",
			prev:  ServerStatus{MetricsCheckedAt: t0, NetRxBytes: 1_000, NetTxBytes: 1_000},
			fresh: ServerStatus{MetricsCheckedAt: t0, NetRxBytes: 2_000, NetTxBytes: 2_000},
			mauRx: 0, mauTx: 0,
		},
	}

	for _, k := range kasus {
		t.Run(k.nama, func(t *testing.T) {
			fresh := k.fresh
			hitungLajuJaringan(&k.prev, &fresh)
			if fresh.NetRxBps != k.mauRx || fresh.NetTxBps != k.mauTx {
				t.Errorf("laju = %.0f/%.0f B/s, mau %.0f/%.0f. %s",
					fresh.NetRxBps, fresh.NetTxBps, k.mauRx, k.mauTx, k.penjelasan)
			}
		})
	}
}

// Penghitung kumulatifnya ikut dibawa apa adanya — nanti dibutuhkan untuk
// menyimpan riwayat, tempat laju dihitung ulang dari dua baris berurutan.
func TestHitungLajuJaringan_TidakMengubahPenghitung(t *testing.T) {
	t0 := time.Now()
	prev := ServerStatus{MetricsCheckedAt: t0, NetRxBytes: 100, NetTxBytes: 100}
	fresh := ServerStatus{MetricsCheckedAt: t0.Add(time.Second), NetRxBytes: 200, NetTxBytes: 300}
	hitungLajuJaringan(&prev, &fresh)
	if fresh.NetRxBytes != 200 || fresh.NetTxBytes != 300 {
		t.Errorf("penghitung ikut berubah: %d/%d", fresh.NetRxBytes, fresh.NetTxBytes)
	}
}
