package pelican

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

func listAll[T any](
	ctx context.Context,
	client *Client,
	path string,
	includes ...string,
) ([]T, error) {
	const firstPage = 1

	items := make([]T, 0)
	page := firstPage

	for {
		response, err := listPage[T](
			ctx,
			client,
			path,
			page,
			includes,
		)
		if err != nil {
			return nil, fmt.Errorf(
				"pelican: list %s page %d: %w",
				path,
				page,
				err,
			)
		}

		items = append(items, response.Data...)

		totalPages := response.Meta.Pagination.TotalPages

		// Pelican responses without pagination metadata are treated
		// as single-page responses.
		if totalPages <= 1 || page >= totalPages {
			break
		}

		page++
	}

	return items, nil
}

func listPage[T any](
	ctx context.Context,
	client *Client,
	path string,
	page int,
	includes []string,
) (*ListResponse[T], error) {
	query := url.Values{}
	query.Set("page", strconv.Itoa(page))
	if len(includes) > 0 {
		query.Set("include", strings.Join(includes, ","))
	}

	endpoint := path + "?" + query.Encode()

	var response ListResponse[T]

	if err := client.do(
		ctx,
		http.MethodGet,
		endpoint,
		nil,
		&response,
	); err != nil {
		return nil, err
	}

	return &response, nil
}

// ListServerSnapshot verifies the full listing before authorizing deletion.
func (c *Client) ListServerSnapshot(ctx context.Context, assignments bool) ([]ServerResource, bool, error) {
	includes := []string{}
	if assignments {
		includes = append(includes, "allocations")
	}
	items := []ServerResource{}
	total, pages := -1, -1
	for page := 1; page <= 10000; page++ {
		response, err := listPage[ServerResource](ctx, c, "/servers", page, includes)
		if err != nil {
			return nil, false, err
		}
		p := response.Meta.Pagination
		if p.TotalPages == 0 && page == 1 {
			return response.Data, false, nil
		}
		if p.CurrentPage != page || p.TotalPages < page || p.TotalPages > 10000 || p.Total < 0 {
			return nil, false, errors.New("pelican: invalid server pagination")
		}
		if page == 1 {
			total, pages = p.Total, p.TotalPages
		}
		if total != p.Total || pages != p.TotalPages || (page < pages && len(response.Data) == 0) {
			return nil, false, errors.New("pelican: server listing changed during pagination")
		}
		items = append(items, response.Data...)
		if page == pages {
			if len(items) != total {
				return nil, false, errors.New("pelican: incomplete server listing")
			}
			return items, true, nil
		}
	}
	return nil, false, errors.New("pelican: server page limit reached")
}
