package servers

import (
	"strconv"
	"strings"
)

// metricsScript mengumpulkan vital sign server dalam SATU SSH round-trip
// (bukan satu perintah per metrik) — sama seperti homepoin, dipertahankan
// untuk paritas field yang ditampilkan. `top -bn1` butuh ~1 detik sampling;
// ini biaya yang sengaja diterima demi akurasi CPU%, tapi lihat catatan di
// Collector kenapa panggilan ini TIDAK dijalankan untuk semua server setiap
// tick — hanya untuk server yang statusnya sudah diketahui online & sedang
// "diperhatikan".
const metricsScript = `echo -n "METRICS:"; \
echo -n "OS_NAME=$(grep PRETTY_NAME /etc/os-release 2>/dev/null | cut -d= -f2 | tr -d '"' | sed 's/[;=]//g' | xargs);"; \
echo -n "HOSTNAME=$(hostname -s 2>/dev/null || uname -n | cut -d. -f1);"; \
echo -n "UPTIME=$(cut -d. -f1 /proc/uptime 2>/dev/null);"; \
echo -n "MEM_USED=$(free -m | awk 'NR==2{print $3}');"; \
echo -n "MEM_TOTAL=$(free -m | awk 'NR==2{print $2}');"; \
echo -n "DISK_USED=$(df -BG / 2>/dev/null | awk 'NR==2{gsub(/G/,"",$3); print $3}');"; \
echo -n "DISK_TOTAL=$(df -BG / 2>/dev/null | awk 'NR==2{gsub(/G/,"",$2); print $2}');"; \
echo -n "CPU_CORES=$(nproc 2>/dev/null || echo 1);"; \
echo -n "NET=$(awk 'NR>2 { sub(/:/, " "); if ($1 !~ /^(lo|veth|docker|br-|virbr|tun|tap)/) { rx += $2; tx += $10 } } END { printf "%d %d", rx+0, tx+0 }' /proc/net/dev 2>/dev/null);"; echo "CPU_USED_PCT=$(top -bn1 | grep '%Cpu' | sed -n 's/.*, *\([0-9.]*\)%* id.*/\1/p' | awk 'NF{printf "%.0f", 100-$1; exit} END{if(!NR) print 0}')"`

// applyMetricsOutput mengisi ServerStatus dari output script metrik remote.
func applyMetricsOutput(st *ServerStatus, stdout string) {
	for _, line := range strings.Split(stdout, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "METRICS:") {
			continue
		}
		payload := strings.TrimPrefix(line, "METRICS:")
		for _, part := range strings.Split(payload, ";") {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			kv := strings.SplitN(part, "=", 2)
			if len(kv) != 2 {
				continue
			}
			key, val := kv[0], strings.TrimSpace(kv[1])
			switch key {
			case "NET":
				// Dua angka dipisah spasi: rx lalu tx, keduanya kumulatif.
				// Server tanpa /proc/net/dev (jarang, tapi ada di container
				// tertentu) mengirim nilai kosong — dibiarkan nol, bukan
				// ditebak.
				if f := strings.Fields(val); len(f) == 2 {
					st.NetRxBytes = parseInt64(f[0])
					st.NetTxBytes = parseInt64(f[1])
				}
			case "OS_NAME":
				st.OSName = val
			case "HOSTNAME":
				st.Hostname = val
			case "UPTIME":
				st.UptimeSeconds = parseInt64(val)
			case "MEM_USED":
				st.MemUsedMB = parseInt64(val)
			case "MEM_TOTAL":
				st.MemTotalMB = parseInt64(val)
			case "DISK_USED":
				st.DiskUsedGB = parseFloat64(val)
			case "DISK_TOTAL":
				st.DiskTotalGB = parseFloat64(val)
			case "CPU_CORES":
				st.CPUCores = int(parseInt64(val))
			case "CPU_USED_PCT":
				st.CPUUsedPct = parseFloat64(val)
			}
		}
	}
}

func parseInt64(raw string) int64 {
	n, _ := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
	return n
}

func parseFloat64(raw string) float64 {
	n, _ := strconv.ParseFloat(strings.TrimSpace(raw), 64)
	return n
}

// hitungLajuJaringan mengisi laju byte/detik dari selisih dua sampel.
//
// Penghitung di /proc/net/dev KUMULATIF sejak boot, jadi lajunya hanya ada
// kalau ada sampel sebelumnya untuk dibandingkan. Sampel pertama sebuah
// server karena itu melaporkan laju nol, bukan angka besar yang sebenarnya
// adalah total sejak server menyala.
//
// Jaraknya diambil dari selisih waktu SUNGGUHAN kedua sampel, bukan dari
// interval yang dijadwalkan: collector memakai 15 detik untuk server yang
// tabnya terbuka, 90 detik untuk yang tidak, dan 5 menit untuk yang belum
// pernah terbaca — memakai angka jadwal akan salah tiap kali statusnya
// berpindah.
func hitungLajuJaringan(prev, fresh *ServerStatus) {
	if prev == nil || fresh == nil {
		return
	}
	if prev.MetricsCheckedAt.IsZero() || fresh.MetricsCheckedAt.IsZero() {
		return
	}
	// Tanpa penghitung di sampel sebelumnya, "nol" tidak bisa dibedakan dari
	// "belum pernah terbaca" — dan menganggapnya nol akan melaporkan seluruh
	// trafik sejak boot sebagai laju satu interval.
	if prev.NetRxBytes == 0 && prev.NetTxBytes == 0 {
		return
	}
	detik := fresh.MetricsCheckedAt.Sub(prev.MetricsCheckedAt).Seconds()
	if detik <= 0 {
		return
	}
	// Selisih NEGATIF berarti penghitungnya mundur: server baru reboot, atau
	// penghitung 32-bit melingkar. Dibuang, bukan ditampilkan — satu reboot
	// tidak boleh muncul di layar sebagai lonjakan trafik raksasa.
	if fresh.NetRxBytes >= prev.NetRxBytes {
		fresh.NetRxBps = float64(fresh.NetRxBytes-prev.NetRxBytes) / detik
	}
	if fresh.NetTxBytes >= prev.NetTxBytes {
		fresh.NetTxBps = float64(fresh.NetTxBytes-prev.NetTxBytes) / detik
	}
}
