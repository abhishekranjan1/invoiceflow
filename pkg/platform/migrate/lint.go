package migrate

import (
	"fmt"
	"io/fs"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

const (
	upSuffix   = ".up.sql"
	downSuffix = ".down.sql"
)

var nameRE = regexp.MustCompile(`^(\d{4})_([a-z0-9_]+)$`)

// Lint checks that dir in fsys holds migrations as pairs NNNN_name.up.sql and
// NNNN_name.down.sql, numbered 0001, 0002, ... without gaps, and returns the first problem.
func Lint(fsys fs.FS, dir string) error {
	entries, err := fs.ReadDir(fsys, dir)
	if err != nil {
		return fmt.Errorf("migrate: read %s: %w", dir, err)
	}
	type pair struct{ up, down string }
	pairs := map[int]*pair{}
	var numbers []int
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		file := e.Name()
		var base string
		isUp := strings.HasSuffix(file, upSuffix)
		switch {
		case isUp:
			base = strings.TrimSuffix(file, upSuffix)
		case strings.HasSuffix(file, downSuffix):
			base = strings.TrimSuffix(file, downSuffix)
		default:
			return fmt.Errorf("migrate: %s is not named NNNN_name%s or NNNN_name%s", file, upSuffix, downSuffix)
		}
		m := nameRE.FindStringSubmatch(base)
		if m == nil {
			return fmt.Errorf("migrate: %s does not match NNNN_name (four digits, then lower-case name)", file)
		}
		n, _ := strconv.Atoi(m[1])
		p := pairs[n]
		if p == nil {
			p = &pair{}
			pairs[n] = p
			numbers = append(numbers, n)
		}
		slot := &p.down
		if isUp {
			slot = &p.up
		}
		if *slot != "" {
			return fmt.Errorf("migrate: number %04d is used twice (%s and %s)", n, *slot, file)
		}
		*slot = base
	}
	sort.Ints(numbers)
	for i, n := range numbers {
		if want := i + 1; n != want {
			return fmt.Errorf("migrate: expected migration %04d but found %04d (numbers must be consecutive from 0001)", want, n)
		}
		p := pairs[n]
		switch {
		case p.up == "":
			return fmt.Errorf("migrate: %04d has a down file but no up file", n)
		case p.down == "":
			return fmt.Errorf("migrate: %04d has an up file but no down file", n)
		case p.up != p.down:
			return fmt.Errorf("migrate: %04d up and down names differ (%s, %s)", n, p.up, p.down)
		}
	}
	return nil
}
