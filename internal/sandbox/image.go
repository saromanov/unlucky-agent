package sandbox

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

const imageDigestTimeout = 30 * time.Second

func ImageDigest(image string) (string, error) {
	if image == "" {
		return "", nil
	}

	ctx, cancel := context.WithTimeout(context.Background(), imageDigestTimeout)
	defer cancel()

	out, err := exec.CommandContext(ctx, "docker", "image", "inspect", "-f", "{{.Id}}", image).CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("image digest for %s: %w: %s", image, err, strings.TrimSpace(string(out)))
	}

	return strings.TrimSpace(string(out)), nil
}
