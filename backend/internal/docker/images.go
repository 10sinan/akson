package docker

import (
	"context"

	"github.com/docker/docker/api/types/image"
)

// TagImage adds the tag target to the image source (an id or another tag).
func (c *Client) TagImage(ctx context.Context, source, target string) error {
	return c.cli.ImageTag(ctx, source, target)
}

// RemoveImage removes an image reference without forcing: when the image has other
// tags only this tag goes, and an image a container still uses is left alone.
func (c *Client) RemoveImage(ctx context.Context, ref string) error {
	_, err := c.cli.ImageRemove(ctx, ref, image.RemoveOptions{PruneChildren: true})
	return err
}

// ImageID returns the id of a local image reference (an id or tag), or an error when
// it is not present.
func (c *Client) ImageID(ctx context.Context, ref string) (string, error) {
	img, _, err := c.cli.ImageInspectWithRaw(ctx, ref)
	if err != nil {
		return "", err
	}
	return img.ID, nil
}
