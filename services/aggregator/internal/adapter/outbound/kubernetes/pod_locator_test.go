package kubernetes

import "testing"

func TestCopyNamesFollowAppendixA(t *testing.T) {
	if copyName("shard-2", "pg-shard-2-0") != "shard-2" || copyName("shard-2", "pg-shard-2-1") != "shard-2-r1" {
		t.Fatal("unit names do not follow shard-n and shard-n-r1")
	}
}

func TestPatroniRolesMapToPrimaryAndReplica(t *testing.T) {
	var leader, follower pod
	leader.Metadata.Labels = map[string]string{RoleLabel: "master"}
	follower.Metadata.Labels = map[string]string{RoleLabel: "replica"}

	if roleOf(leader) != "primary" || roleOf(follower) != "replica" {
		t.Fatal("role mapping broken")
	}
}
