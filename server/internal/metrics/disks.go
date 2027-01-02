// SPDX-License-Identifier: AGPL-3.0-or-later

package metrics

import (
	"fmt"
	"log/slog"
	"syscall"

	"github.com/prometheus/client_golang/prometheus"
)

var (
	diskFree = prometheus.NewDesc("kilroy_disk_free_bytes", "Space that the server can still use on the disk of a folder.", []string{"folder"}, nil)
	diskSize = prometheus.NewDesc("kilroy_disk_size_bytes", "Size of the disk of a folder.", []string{"folder"}, nil)
)

// disks looks at the disks that the server writes to. In a container, every folder without a
// volume is on the disk where Docker keeps its data, and so are volumes, unless they were moved.
type disks struct {
	folders map[string]string
	logger  *slog.Logger
}

func (disks) Describe(ch chan<- *prometheus.Desc) {
	ch <- diskFree
	ch <- diskSize
}

func (d disks) Collect(ch chan<- prometheus.Metric) {
	for name, folder := range d.folders {
		free, size, err := space(folder)
		if err != nil {
			d.logger.Warn("the free disk space is unknown", "folder", name, "error", err)
			continue
		}
		ch <- prometheus.MustNewConstMetric(diskFree, prometheus.GaugeValue, free, name)
		ch <- prometheus.MustNewConstMetric(diskSize, prometheus.GaugeValue, size, name)
	}
}

// space returns how many bytes a disk has left for users other than root, and how many in all.
func space(folder string) (free, size float64, err error) {
	var disk syscall.Statfs_t
	if err := syscall.Statfs(folder, &disk); err != nil {
		return 0, 0, fmt.Errorf("look at the disk: %w", err)
	}
	block := float64(disk.Bsize)
	return float64(disk.Bavail) * block, float64(disk.Blocks) * block, nil
}
