package store

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/feature/dynamodb/attributevalue"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
)

const (
	// defaultSearchPageItems is how many messages one query reads before
	// filtering: about half a megabyte with their search text.
	defaultSearchPageItems = 200
	// defaultSearchMaxPages bounds one search call to a few thousand messages
	// read; the caller goes on from NextUID (ADR-009, phase 1).
	defaultSearchMaxPages = 10
)

// SearchPage is a page of matches, newest first. NextUID, when set, is where
// the next call goes on: the folder holds older messages not read yet.
// Scanned counts the messages read.
type SearchPage struct {
	Messages []Message
	NextUID  int64
	Scanned  int
}

// SearchMessages finds the user's messages in folder, newest first, whose
// search text (subject, addresses and the start of the text, lowercase)
// contains every term, a lowercase substring, so Thai matches without word
// breaks (ADR-009). It reads at most a bounded part of the folder per call
// and stops early once it has limit matches.
func (s *Store) SearchMessages(ctx context.Context, userID, folder string, terms []string, beforeUID int64, limit int32) (SearchPage, error) {
	if err := validateMessageKey(userID, folder); err != nil {
		return SearchPage{}, err
	}
	if len(terms) == 0 || beforeUID < 0 || limit <= 0 {
		return SearchPage{}, fmt.Errorf("%w: %d terms, cursor %d, limit %d", ErrInvalidKey, len(terms), beforeUID, limit)
	}
	in, err := s.searchQuery(userID, folder, terms)
	if err != nil {
		return SearchPage{}, err
	}
	if beforeUID > 0 {
		in.ExclusiveStartKey = itemKey("USR#"+userID, messageSK(folder, beforeUID))
	}
	var page SearchPage
	for range s.searchPages() {
		out, err := s.db.Query(ctx, in)
		if err != nil {
			return SearchPage{}, fmt.Errorf("store: search messages of %s: %w", userID, err)
		}
		found := make([]Message, 0, len(out.Items))
		if err := attributevalue.UnmarshalListOfMaps(out.Items, &found); err != nil {
			return SearchPage{}, fmt.Errorf("store: decode messages of %s: %w", userID, err)
		}
		for _, m := range found {
			page.Messages = append(page.Messages, withEmptyLists(m))
		}
		page.Scanned += int(out.ScannedCount)
		if page.NextUID, err = uidOf(out.LastEvaluatedKey); err != nil {
			return SearchPage{}, err
		}
		if len(page.Messages) >= int(limit) {
			// The rest of this round is read again next time, from the last match kept.
			page.Messages = page.Messages[:limit]
			page.NextUID = page.Messages[limit-1].UID
			break
		}
		if page.NextUID == 0 {
			break
		}
		in.ExclusiveStartKey = out.LastEvaluatedKey
	}
	return page, nil
}

// searchQuery reads the folder's messages newest first, keeping those whose
// search text holds every term.
func (s *Store) searchQuery(userID, folder string, terms []string) (*dynamodb.QueryInput, error) {
	names, projection := projectionOf(messageAttributes)
	names["#search"] = "searchText"
	values := map[string]types.AttributeValue{":pk": str("USR#" + userID), ":prefix": str("MSG#" + folder + "#")}
	conditions := make([]string, len(terms))
	for i, term := range terms {
		if term == "" {
			return nil, fmt.Errorf("%w: empty search term", ErrInvalidKey)
		}
		key := ":t" + strconv.Itoa(i)
		values[key] = str(term)
		conditions[i] = "contains(#search, " + key + ")"
	}
	return &dynamodb.QueryInput{
		TableName:                 aws.String(s.table),
		KeyConditionExpression:    aws.String("PK = :pk AND begins_with(SK, :prefix)"),
		FilterExpression:          aws.String(strings.Join(conditions, " AND ")),
		ExpressionAttributeNames:  names,
		ExpressionAttributeValues: values,
		ProjectionExpression:      aws.String(projection),
		ScanIndexForward:          aws.Bool(false),
		Limit:                     aws.Int32(s.searchPageSize()),
	}, nil
}

func (s *Store) searchPageSize() int32 {
	if s.searchPageItems > 0 {
		return s.searchPageItems
	}
	return defaultSearchPageItems
}

func (s *Store) searchPages() int {
	if s.searchMaxPages > 0 {
		return s.searchMaxPages
	}
	return defaultSearchMaxPages
}

// uidOf is the UID in a message key, or 0 when there is no key: the folder
// was read to its end.
func uidOf(key map[string]types.AttributeValue) (int64, error) {
	if key == nil {
		return 0, nil
	}
	sk, ok := key["SK"].(*types.AttributeValueMemberS)
	if !ok {
		return 0, fmt.Errorf("store: search stopped at a key without SK")
	}
	i := strings.LastIndexByte(sk.Value, '#')
	uid, err := strconv.ParseInt(sk.Value[i+1:], 10, 64)
	if err != nil || uid <= 0 {
		return 0, fmt.Errorf("store: search stopped at a key that is not a message: %q", sk.Value)
	}
	return uid, nil
}
