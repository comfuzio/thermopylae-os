package netd

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/comfuzio/thermopylae-os/internal/config"
	"github.com/comfuzio/thermopylae-os/internal/gamecache"
)

const lsblk = `{"blockdevices":[
 {"name":"sda","path":"/dev/sda","size":120000000000,"model":"Own ","serial":"A","tran":"sata","rota":false,"ro":false,"type":"disk","fstype":null,"uuid":null,"label":null,"mountpoints":[null],"children":[
   {"name":"sda1","path":"/dev/sda1","size":1000000000,"model":null,"serial":null,"tran":null,"rota":false,"ro":false,"type":"part","fstype":"vfat","uuid":"1","label":"ESP","mountpoints":["/boot"]}]},
 {"name":"sdb","path":"/dev/sdb","size":2000000000000,"model":"Big","serial":"B","tran":"sata","rota":true,"ro":false,"type":"disk","fstype":null,"uuid":null,"label":null,"mountpoints":[null],"children":[
   {"name":"sdb1","path":"/dev/sdb1","size":1000000000,"model":null,"serial":null,"tran":null,"rota":true,"ro":false,"type":"part","fstype":"ntfs","uuid":"2","label":"Photos","mountpoints":[null]}]},
 {"name":"sdc","path":"/dev/sdc","size":2000000000000,"model":"Raid","serial":"C","tran":"sata","rota":true,"ro":false,"type":"disk","fstype":null,"uuid":null,"label":null,"mountpoints":[null],"children":[
   {"name":"md0","path":"/dev/md0","size":1000000000,"model":null,"serial":null,"tran":null,"rota":true,"ro":false,"type":"raid1","fstype":null,"uuid":null,"label":null,"mountpoints":[null]}]},
 {"name":"nvme1n1","path":"/dev/nvme1n1","size":2000000000000,"model":"Games","serial":"D","tran":"nvme","rota":false,"ro":false,"type":"disk","fstype":"btrfs","uuid":"0f0e0d0c-0b0a-4908-8706-050403020100","label":"thermo-games","mountpoints":["/run/thermo-disks/games"]},
 {"name":"zram0","path":"/dev/zram0","size":8000000000,"model":null,"serial":null,"tran":null,"rota":false,"ro":false,"type":"disk","fstype":"swap","uuid":null,"label":null,"mountpoints":["[SWAP]"]},
 {"name":"sr0","path":"/dev/sr0","size":8000000000,"model":"DVD","serial":"E","tran":"sata","rota":true,"ro":false,"type":"rom","fstype":null,"uuid":null,"label":null,"mountpoints":[null]}]}`

func TestDisks(t *testing.T) {
	c := &config.Config{Disks: []config.Disk{{Name: "games", UUID: "0f0e0d0c-0b0a-4908-8706-050403020100"}}}
	l, err := parseDisks([]byte(lsblk), c)
	if err != nil || len(l) != 4 {
		t.Fatal(l, err)
	}
	if !l[0].System || l[1].System || !l[2].System || l[3].System {
		t.Errorf("system: %+v", l)
	}
	if l[1].Empty || !slices.Equal(l[1].Holds, []string{"ntfs Photos"}) || !l[1].Spins {
		t.Errorf("%+v", l[1])
	}
	if l[3].Name != "games" || l[3].Label != "games" || l[3].Ready == "" {
		t.Errorf("%+v", l[3])
	}
	for _, x := range l {
		_, err := findDisk(l, DiskWish{Path: x.Path, Serial: x.Serial, Size: x.Size})
		if (err == nil) != (x.Path == "/dev/sdb") {
			t.Errorf("%s: %v", x.Path, err)
		}
	}
	// The path belongs to another disk now.
	if _, err := findDisk(l, DiskWish{Path: "/dev/sdb", Serial: "Z", Size: l[1].Size}); err == nil {
		t.Error("another disk was accepted")
	}
}

func TestOfDisk(t *testing.T) {
	if got := ofDisk("/dev/sda", []string{"/dev/sda", "/dev/sda1", "/dev/sda12", "/dev/sdaa", "/dev/sdaa1"}); !slices.Equal(got, []string{"/dev/sda", "/dev/sda1", "/dev/sda12"}) {
		t.Error(got)
	}
	if got := ofDisk("/dev/nvme0n1", []string{"/dev/nvme0n1", "/dev/nvme0n1p2", "/dev/nvme0n10", "/dev/nvme0n10p1", "/dev/nvme0n1p"}); !slices.Equal(got, []string{"/dev/nvme0n1", "/dev/nvme0n1p2"}) {
		t.Error(got)
	}
	if u := newUUID(); len(u) != 36 || u == newUUID() || u[14] != '4' {
		t.Error(u)
	}
}

func TestReadLog(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "access.log")
	line := `[steam] 10.0.0.2 / - - - [x] "GET / HTTP/1.1" 200 100 "-" "a" "HIT" "h" "-"` + "\n"
	os.WriteFile(path, []byte(line+line+line[:20]), 0o644)
	n := cacheCount{Traffic: map[string]gamecache.Traffic{}}
	read := func() { readLog(dir, &n) }
	read()
	read()
	if n.Traffic["steam"].Hit != 200 || n.Offset != int64(2*len(line)) {
		t.Error("half a line, or a line twice", n)
	}
	os.WriteFile(path, []byte(line), 0o644) // emptied, and written again
	read()
	if n.Traffic["steam"].Hit != 300 {
		t.Error(n)
	}
	os.Remove(path)
	os.Symlink("/etc/passwd", path)
	if _, err := readLog(dir, &n); err == nil || strings.Contains(err.Error(), "no such") {
		t.Error("a link was followed", err)
	}
}

func TestMountSource(t *testing.T) {
	const info = "36 35 0:30 / /run/thermo-disks/games rw,noatime shared:1 - btrfs /dev/sdb rw\n37 35 0:31 / /run/thermo-disks/games2 rw - btrfs /dev/sdc rw\n"
	if a, b, c := mountSource(info, "/run/thermo-disks/games"), mountSource(info, "/run/thermo-disks/games2"), mountSource(info, "/run"); a != "/dev/sdb" || b != "/dev/sdc" || c != "" {
		t.Error(a, b, c)
	}
}

func TestMemoryOf(t *testing.T) {
	if n := memoryOf("anon 100\nfile 5000\nkernel 20\nshmem 3\ninactive_file 4000\nanon_thp 7\n"); n != 123 {
		t.Error(n)
	}
}

func TestLastWords(t *testing.T) {
	for in, want := range map[string]string{
		"[10:15:20 AM] Retrieved product metadata      07.8\nDownloading..: 0%\nDownloading..: 27%\n\n": "Downloading..: 27%",
		"[10:15:13 AM] Starting Starcraft Remastered\n────────\n":                                       "Starting Starcraft Remastered",
		"": "",
	} {
		if got := lastWords(in); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
}

func TestBlank(t *testing.T) {
	const size = 600 << 20
	for name, c := range map[string]struct {
		at    int64
		write []byte
		want  bool
	}{
		"zeros":             {want: true},
		"a partition table": {at: 510, write: []byte{0x55, 0xaa}},
		"a GPT copy":        {at: size - 512, write: []byte("EFI PART")},
		"a RAID superblock": {at: size - 65536, write: []byte{0xfc, 0x4e, 0x2b, 0xa9}},
		"data in between":   {at: 100 << 20, write: bytes.Repeat([]byte{7}, 20<<20)},
	} {
		f, err := os.Create(filepath.Join(t.TempDir(), "disk"))
		if err != nil {
			t.Fatal(err)
		}
		if err := errors.Join(f.Truncate(size), func() error { _, err := f.WriteAt(c.write, c.at); return err }()); err != nil {
			t.Fatal(err)
		}
		if got, err := blankAt(f, size); err != nil || got != c.want {
			t.Errorf("%s: %v, %v", name, got, err)
		}
		f.Close()
	}
	if got, _ := blankAt(bytes.NewReader(bytes.Repeat([]byte{0xff}, 40<<20)), 40<<20); !got {
		t.Error("only ones: not blank")
	}
	if got, _ := blankAt(bytes.NewReader(bytes.Repeat([]byte{0x42}, 40<<20)), 40<<20); got {
		t.Error("only 0x42: blank")
	}
}
