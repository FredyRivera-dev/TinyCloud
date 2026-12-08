package deploy

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

func TestVolumeUsageParsesSystemDF(t *testing.T) {
	runner := &recordingRunner{respond: func(args []string) ([]byte, error) {
		if strings.HasPrefix(strings.Join(args, " "), "system df -v --format json") {
			return []byte(`{"Volumes":[` +
				`{"Name":"tinycloud-dev_db-data","Labels":"com.docker.compose.project=tinycloud-dev,tinycloud.infra=true","Size":"1.5GB"},` +
				`{"Name":"tc-shop_data","Labels":"tinycloud.project=shop,com.docker.compose.project=tc-shop","Size":"2GiB"}` +
				`]}`), nil
		}
		return nil, nil
	}}
	docker := &Docker{Runner: runner}

	volumes, err := docker.VolumeUsage(context.Background())
	if err != nil {
		t.Fatalf("volume usage: %v", err)
	}
	if !runner.has("docker system df -v --format json") {
		t.Fatalf("unexpected calls: %v", runner.calls)
	}
	if len(volumes) != 2 {
		t.Fatalf("volumes = %d, want 2", len(volumes))
	}
	if volumes[0].Name != "tinycloud-dev_db-data" || volumes[0].Bytes != 1_500_000_000 {
		t.Fatalf("unexpected infra volume: %+v", volumes[0])
	}
	if volumes[0].Labels["tinycloud.infra"] != "true" {
		t.Fatalf("infra label missing: %+v", volumes[0].Labels)
	}
	if volumes[1].Labels["tinycloud.project"] != "shop" {
		t.Fatalf("project label missing: %+v", volumes[1].Labels)
	}
	if volumes[1].Bytes != 2<<30 {
		t.Fatalf("volume bytes = %d, want %d", volumes[1].Bytes, int64(2<<30))
	}
}

func TestStatsMarksInfraContainers(t *testing.T) {
	const (
		infraID   = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
		projectID = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	)
	runner := &recordingRunner{respond: func(args []string) ([]byte, error) {
		joined := strings.Join(args, " ")
		switch {
		case strings.HasPrefix(joined, "stats --no-stream"):
			return []byte(fmt.Sprintf(
				"{\"ID\":%q,\"CPUPerc\":\"3.5%%\",\"MemUsage\":\"128MiB / 1GiB\",\"PIDs\":\"5\",\"NetIO\":\"1kB / 2kB\"}\n"+
					"{\"ID\":%q,\"CPUPerc\":\"12.5%%\",\"MemUsage\":\"256MiB / 2GiB\",\"PIDs\":\"9\",\"NetIO\":\"3kB / 4kB\"}\n",
				infraID, projectID)), nil
		case strings.Contains(joined, "label=tinycloud.infra=true"):
			return []byte(infraID[:12] + "\n"), nil
		case strings.Contains(joined, "label=tinycloud.managed=true"):
			return []byte(projectID[:12] + "\n"), nil
		case strings.HasPrefix(joined, "inspect "):
			return []byte(fmt.Sprintf(`[
				{"Id":%q,"Name":"/tinycloud-api","State":{"Status":"running","Running":true},"Config":{"Image":"tinycloud-api","Labels":{"com.docker.compose.service":"api"}}},
				{"Id":%q,"Name":"/shop-api-1","State":{"Status":"running","Running":true},"Config":{"Image":"shop-api","Labels":{"tinycloud.project-id":"p1","tinycloud.service":"api"}}}
			]`, infraID, projectID)), nil
		}
		return nil, nil
	}}
	docker := &Docker{Runner: runner}

	infos, err := docker.Stats(context.Background())
	if err != nil {
		t.Fatalf("stats: %v", err)
	}
	if len(infos) != 2 {
		t.Fatalf("containers = %d, want 2", len(infos))
	}
	for _, info := range infos {
		switch info.ID {
		case infraID:
			if !info.Infra {
				t.Fatalf("infra container not marked: %+v", info)
			}
			if info.Service != "api" || info.CPUPercent != 3.5 {
				t.Fatalf("unexpected infra stats: %+v", info)
			}
		case projectID:
			if info.Infra {
				t.Fatalf("project container marked as infra: %+v", info)
			}
		default:
			t.Fatalf("unexpected container: %+v", info)
		}
	}
}

func TestParseDockerLabels(t *testing.T) {
	labels := parseDockerLabels("tinycloud.project=shop, com.docker.compose.project=tc-shop, broken")
	if labels["tinycloud.project"] != "shop" || labels["com.docker.compose.project"] != "tc-shop" {
		t.Fatalf("unexpected labels: %+v", labels)
	}
	if _, ok := labels["broken"]; ok {
		t.Fatalf("label without = must be ignored: %+v", labels)
	}
}
