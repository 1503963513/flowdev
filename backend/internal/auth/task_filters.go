package auth

import (
	"fmt"
	"strconv"
	"strings"
)

// maxTaskFilterLabels bounds request-derived SQL parameters. A project can own at
// most 100 labels, so larger filters cannot add useful matches.
const maxTaskFilterLabels = 100

// appendTaskTaxonomyFilter adds classification filters shared by project task
// lists and cross-project task lists. Label filters use AND semantics.
func appendTaskTaxonomyFilter(where []string, args []any, categoryID string, labelIDs []string, uncategorized, unlabeled bool) ([]string, []any, error) {
	category := strings.TrimSpace(categoryID)
	if category != "" {
		switch strings.ToLower(category) {
		case "none", "uncategorized", "unclassified":
			uncategorized = true
		default:
			if !validUserID(category) || uncategorized {
				return nil, nil, ErrInvalidTaskFilter
			}
			args = append(args, category)
			where = append(where, fmt.Sprintf("t.category_id=$%d::bigint", len(args)))
		}
	}
	if uncategorized {
		where = append(where, "t.category_id IS NULL")
	}

	labels, err := normalizeTaskFilterLabelIDs(labelIDs)
	if err != nil {
		return nil, nil, err
	}
	if unlabeled && len(labels) > 0 {
		return nil, nil, ErrInvalidTaskFilter
	}
	if unlabeled {
		where = append(where, "NOT EXISTS(SELECT 1 FROM task_labels filter_tl WHERE filter_tl.task_id=t.id)")
	} else if len(labels) > 0 {
		placeholders := make([]string, 0, len(labels))
		for _, id := range labels {
			args = append(args, id)
			placeholders = append(placeholders, fmt.Sprintf("$%d::bigint", len(args)))
		}
		where = append(where, fmt.Sprintf("(SELECT count(DISTINCT filter_tl.label_id) FROM task_labels filter_tl WHERE filter_tl.task_id=t.id AND filter_tl.label_id IN (%s)) = %d", strings.Join(placeholders, ","), len(labels)))
	}
	return where, args, nil
}

func normalizeTaskFilterLabelIDs(values []string) ([]string, error) {
	if len(values) == 0 {
		return nil, nil
	}
	seen := make(map[string]struct{}, len(values))
	result := make([]string, 0, len(values))
	for _, raw := range values {
		parsed, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
		if err != nil || parsed <= 0 {
			return nil, ErrInvalidTaskFilter
		}
		id := strconv.FormatInt(parsed, 10)
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		result = append(result, id)
		if len(result) > maxTaskFilterLabels {
			return nil, ErrInvalidTaskFilter
		}
	}
	return result, nil
}
