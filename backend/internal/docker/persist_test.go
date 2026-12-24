package docker

import (
	"reflect"
	"testing"

	"github.com/docker/docker/api/types/container"
)

func TestNormalizePersistPaths(t *testing.T) {
	got, err := NormalizePersistPaths([]string{" /app/data/ ", "", "/app//data", "/var/lib/mysql"})
	if want := []string{"/app/data", "/var/lib/mysql"}; err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, %v; want %v", got, err, want)
	}
	for _, p := range []string{"data", "./data", "/", "//", "/etc", "/app/../etc", "/proc/1", "/dev/shm", "/a:/b", "vol:/data", "/a\nb", "/a\x00"} {
		if got, err := NormalizePersistPaths([]string{p}); err == nil {
			t.Errorf("%q was accepted as %v", p, got)
		}
	}
}

func TestVolumeName(t *testing.T) {
	a := VolumeName("shop", "/data")
	if a != VolumeName("shop", "/data") {
		t.Error("the name must be stable")
	}
	if a == VolumeName("shop", "/data2") || a == VolumeName("blog", "/data") {
		t.Error("names of different folders must differ")
	}
}

func TestCheckNotCodeFolder(t *testing.T) {
	cases := []struct {
		path, workdir string
		volumes       map[string]struct{}
		ok            bool
	}{
		{"/app", "/app", nil, false},
		{"/app", "/app/", nil, false},
		{"/srv", "/srv/app", nil, false},
		{"/app/data", "/app", nil, true},
		{"/application", "/app", nil, true},
		{"/data", "/data", map[string]struct{}{"/data": {}}, true}, // redis
		{"/data", "/data", map[string]struct{}{"/data/": {}}, true},
		{"/data", "", nil, true},
	}
	for _, c := range cases {
		err := checkNotCodeFolder(c.path, &container.Config{WorkingDir: c.workdir, Volumes: c.volumes})
		if (err == nil) != c.ok {
			t.Errorf("%s with WORKDIR %q: err = %v, want ok = %v", c.path, c.workdir, err, c.ok)
		}
	}
	if err := checkNotCodeFolder("/data", nil); err != nil {
		t.Error(err)
	}
}

func TestCheckNestedVolumes(t *testing.T) {
	pg := &container.Config{Volumes: map[string]struct{}{"/var/lib/postgresql/data/": {}}}
	cases := []struct {
		saved []string
		ok    bool
	}{
		{[]string{"/var/lib/postgresql"}, false},
		{[]string{"/var/lib/postgresql/data"}, true},
		{[]string{"/var/lib/postgresql", "/var/lib/postgresql/data"}, true},
		{[]string{"/var/lib/post"}, true},
		{nil, true},
	}
	for _, c := range cases {
		saved := map[string]string{}
		for _, p := range c.saved {
			saved[p] = "v"
		}
		if err := checkNestedVolumes(saved, pg); (err == nil) != c.ok {
			t.Errorf("%v: err = %v, want ok = %v", c.saved, err, c.ok)
		}
	}
}
