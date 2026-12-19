package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
)

const (
	// emptyingTTL ends a hold whose holder died. It is longer than any
	// request that takes one can run (emptyingTimeout).
	emptyingTTL     = time.Minute
	emptyingTimeout = 20 * time.Second
	releaseTimeout  = 3 * time.Second

	// notEmptying is the condition that a domain takes new addresses, with
	// :emptyingOver from emptyingOver.
	notEmptying = "(attribute_not_exists(emptyingSince) OR emptyingSince < :emptyingOver)"
)

// ErrDomainInUse means a change needs an empty domain, and this one has
// mailboxes or aliases, or another domain is an alias of it.
var ErrDomainInUse = errors.New("store: the domain is in use")

// emptyingOver is the time before which a hold has run out.
func (s *Store) emptyingOver() types.AttributeValue {
	return str(s.now().UTC().Add(-emptyingTTL).Format(auditTimeLayout))
}

// whileEmpty runs change if the domain is empty, and holds the domain while
// it does: until change is done, CreateUser and PutAlias refuse the domain,
// and no other domain becomes an alias of it. Its transaction must require
// emptyingSince = held, and end the hold or delete the domain. A super
// admin's change only.
//
// The domain is held first and looked at second. The other order would let a
// mailbox appear in between, on a domain whose mail then goes elsewhere.
func (s *Store) whileEmpty(ctx context.Context, by Actor, name string, change func(ctx context.Context, held string) error) error {
	ctx, cancel := context.WithTimeout(ctx, emptyingTimeout)
	defer cancel()
	held, err := s.holdDomain(ctx, by, name)
	if err != nil {
		return err
	}
	used, err := s.domainInUse(ctx, name)
	if err == nil && used {
		err = ErrDomainInUse
	}
	if err == nil {
		err = change(ctx, held)
	}
	if err != nil {
		if releaseErr := s.releaseDomain(ctx, name, held); releaseErr != nil {
			return errors.Join(err, releaseErr)
		}
	}
	return err
}

// holdDomain marks the domain and returns the mark. A domain someone else
// holds is ErrBusy, and one that is not hosted ErrDomainChanged.
func (s *Store) holdDomain(ctx context.Context, by Actor, name string) (string, error) {
	held := s.now().UTC().Format(auditTimeLayout)
	err := s.transactSuper(ctx, by, []types.TransactWriteItem{{Update: &types.Update{
		TableName: aws.String(s.table), Key: itemKey("DOM#"+name, domainMetaSK),
		UpdateExpression:    aws.String("SET emptyingSince = :held"),
		ConditionExpression: aws.String("attribute_exists(PK) AND " + notEmptying),
		ExpressionAttributeValues: map[string]types.AttributeValue{
			":held": str(held), ":emptyingOver": s.emptyingOver(),
		},
		ReturnValuesOnConditionCheckFailure: types.ReturnValuesOnConditionCheckFailureAllOld,
	}}})
	if cancellationCode(err, 0) == conditionFailed {
		var cancelled *types.TransactionCanceledException
		if errors.As(err, &cancelled) && cancelled.CancellationReasons[0].Item != nil {
			return "", ErrBusy
		}
		return "", ErrDomainChanged
	}
	if err != nil {
		return "", fmt.Errorf("store: hold a domain: %w", err)
	}
	return held, nil
}

// releaseDomain ends a hold early. It is not needed for safety: a hold that
// stays runs out after emptyingTTL.
func (s *Store) releaseDomain(ctx context.Context, name, held string) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), releaseTimeout)
	defer cancel()
	_, err := s.db.UpdateItem(ctx, &dynamodb.UpdateItemInput{
		TableName: aws.String(s.table), Key: itemKey("DOM#"+name, domainMetaSK),
		UpdateExpression:          aws.String("REMOVE emptyingSince"),
		ConditionExpression:       aws.String("emptyingSince = :held"),
		ExpressionAttributeValues: map[string]types.AttributeValue{":held": str(held)},
	})
	var gone *types.ConditionalCheckFailedException
	if err == nil || errors.As(err, &gone) {
		return nil
	}
	return fmt.Errorf("store: release a domain: %w", err)
}

// domainInUse looks for a mailbox or alias on the domain, and for a domain
// that is an alias of it. Every read is strongly consistent.
func (s *Store) domainInUse(ctx context.Context, name string) (bool, error) {
	for _, pk := range []string{mailboxPKPrefix + name, aliasPKPrefix + name} {
		in := s.prefixQuery(pk, "")
		in.Limit = aws.Int32(1)
		out, err := s.db.Query(ctx, in)
		if err != nil {
			return false, fmt.Errorf("store: look for addresses: %w", err)
		}
		if len(out.Items) > 0 {
			return true, nil
		}
	}
	domains, err := s.ListDomains(ctx)
	if err != nil {
		return false, err
	}
	for _, d := range domains {
		if d.Domain.AliasOf == name {
			return true, nil
		}
	}
	return false, nil
}
