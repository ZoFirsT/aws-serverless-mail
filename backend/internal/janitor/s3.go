package janitor

import (
	"context"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
)

// S3API is the part of the S3 client the janitor uses.
type S3API interface {
	s3.ListObjectsV2APIClient
	DeleteObjects(ctx context.Context, in *s3.DeleteObjectsInput, opts ...func(*s3.Options)) (*s3.DeleteObjectsOutput, error)
}

// S3Bucket implements Bucket on the mail store.
type S3Bucket struct {
	Client S3API
	Name   string
}

// List calls visit with each page of objects under prefix.
func (b S3Bucket) List(ctx context.Context, prefix string, visit func([]Object) error) error {
	pages := s3.NewListObjectsV2Paginator(b.Client, &s3.ListObjectsV2Input{Bucket: aws.String(b.Name), Prefix: aws.String(prefix)})
	for pages.HasMorePages() {
		out, err := pages.NextPage(ctx)
		if err != nil {
			return fmt.Errorf("s3 list: %w", err)
		}
		objects := make([]Object, len(out.Contents))
		for i, o := range out.Contents {
			objects[i] = Object{Key: aws.ToString(o.Key), Modified: aws.ToTime(o.LastModified)}
		}
		if err := visit(objects); err != nil {
			return err
		}
	}
	return nil
}

// Delete removes up to 1000 objects. The bucket is versioned: they stay as
// old versions until its lifecycle removes those.
func (b S3Bucket) Delete(ctx context.Context, keys []string) error {
	if len(keys) == 0 {
		return nil
	}
	objects := make([]types.ObjectIdentifier, len(keys))
	for i, key := range keys {
		objects[i] = types.ObjectIdentifier{Key: aws.String(key)}
	}
	out, err := b.Client.DeleteObjects(ctx, &s3.DeleteObjectsInput{
		Bucket: aws.String(b.Name), Delete: &types.Delete{Objects: objects, Quiet: aws.Bool(true)},
	})
	if err != nil {
		return fmt.Errorf("s3 delete: %w", err)
	}
	if len(out.Errors) > 0 {
		first := out.Errors[0]
		return fmt.Errorf("s3 delete: %d of %d objects failed, the first with %s", len(out.Errors), len(keys), aws.ToString(first.Code))
	}
	return nil
}
