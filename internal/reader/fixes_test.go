package reader

import "testing"

func TestHistoricalSpeakersExcludedFromContactGroups(t *testing.T) {
	f := buildFixture(t)
	r := openFixture(t, f)
	_, list := r.Contacts("李四", false, 0, 0)
	if len(list) != 1 {
		t.Fatalf("contacts 李四 = %+v", list)
	}
	if len(list[0].Groups) != 0 {
		t.Fatalf("historical speaker gained contact groups: %+v", list[0])
	}
	total, members, err := r.Members(f.cids["plain"], "", 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if total != 1 || len(members) != 1 || members[0].UID != 99999999 || members[0].Messages != 4 {
		t.Fatalf("historical speaker members total=%d list=%+v", total, members)
	}
	_, peer := r.Contacts("张三", false, 0, 0)
	if len(peer) != 1 || len(peer[0].Groups) != 1 || peer[0].Groups[0].CID != f.cids["group"] {
		t.Fatalf("current member groups = %+v", peer)
	}
}
