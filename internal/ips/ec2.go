package ips

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/feature/ec2/imds"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/aws/aws-sdk-go-v2/service/ec2/types"
)

// EC2 is the Cloud of an instance on Amazon EC2. It reads the instance's
// network interface and region from the instance metadata (IMDSv2) and
// calls EC2 with the instance's own role.
type EC2 struct {
	// Interface overrides the network interface read from the metadata.
	Interface string

	once   sync.Once
	err    error
	client *ec2.Client
	meta   *imds.Client
}

func (c *EC2) init(ctx context.Context) error {
	c.once.Do(func() {
		cfg, err := config.LoadDefaultConfig(ctx, config.WithEC2IMDSRegion())
		if err != nil {
			c.err = fmt.Errorf("ips: aws config: %w", err)
			return
		}
		c.client = ec2.NewFromConfig(cfg)
		c.meta = imds.NewFromConfig(cfg)
	})
	return c.err
}

func (c *EC2) metadata(ctx context.Context, path string) (string, error) {
	out, err := c.meta.GetMetadata(ctx, &imds.GetMetadataInput{Path: path})
	if err != nil {
		return "", err
	}
	defer func() { _ = out.Content.Close() }()
	b, err := io.ReadAll(out.Content)
	return strings.TrimSpace(string(b)), err
}

// NetworkInterface returns Interface, or the primary interface of the
// instance from its metadata.
func (c *EC2) NetworkInterface(ctx context.Context) (string, error) {
	if c.Interface != "" {
		return c.Interface, nil
	}
	if err := c.init(ctx); err != nil {
		return "", err
	}
	mac, err := c.metadata(ctx, "mac")
	if err != nil {
		return "", fmt.Errorf("ips: instance metadata: %w", err)
	}
	return c.metadata(ctx, "network/interfaces/macs/"+mac+"/interface-id")
}

// AssignPrivateAddress adds one secondary private address to eni.
func (c *EC2) AssignPrivateAddress(ctx context.Context, eni string) (string, error) {
	if err := c.init(ctx); err != nil {
		return "", err
	}
	out, err := c.client.AssignPrivateIpAddresses(ctx, &ec2.AssignPrivateIpAddressesInput{
		NetworkInterfaceId: aws.String(eni), SecondaryPrivateIpAddressCount: aws.Int32(1),
	})
	if err != nil {
		return "", err
	}
	if len(out.AssignedPrivateIpAddresses) == 0 {
		return "", errors.New("ips: EC2 assigned no address")
	}
	return aws.ToString(out.AssignedPrivateIpAddresses[0].PrivateIpAddress), nil
}

// UnassignPrivateAddress removes a secondary private address from eni.
func (c *EC2) UnassignPrivateAddress(ctx context.Context, eni, address string) error {
	if err := c.init(ctx); err != nil {
		return err
	}
	_, err := c.client.UnassignPrivateIpAddresses(ctx, &ec2.UnassignPrivateIpAddressesInput{
		NetworkInterfaceId: aws.String(eni), PrivateIpAddresses: []string{address},
	})
	return err
}

// AllocateAddress allocates an Elastic IP tagged afluem=sending and
// afluem-ip=ipID.
func (c *EC2) AllocateAddress(ctx context.Context, ipID string) (string, string, error) {
	if err := c.init(ctx); err != nil {
		return "", "", err
	}
	out, err := c.client.AllocateAddress(ctx, &ec2.AllocateAddressInput{
		Domain: types.DomainTypeVpc,
		TagSpecifications: []types.TagSpecification{{
			ResourceType: types.ResourceTypeElasticIp,
			Tags: []types.Tag{
				{Key: aws.String(TagKey), Value: aws.String(TagValue)},
				{Key: aws.String(TagIPKey), Value: aws.String(ipID)},
			},
		}},
	})
	if err != nil {
		return "", "", err
	}
	return aws.ToString(out.AllocationId), aws.ToString(out.PublicIp), nil
}

// ReleaseAddress releases an Elastic IP.
func (c *EC2) ReleaseAddress(ctx context.Context, allocationID string) error {
	if err := c.init(ctx); err != nil {
		return err
	}
	_, err := c.client.ReleaseAddress(ctx, &ec2.ReleaseAddressInput{AllocationId: aws.String(allocationID)})
	return err
}

// AssociateAddress associates an Elastic IP with a private address of eni.
func (c *EC2) AssociateAddress(ctx context.Context, allocationID, eni, private string) (string, error) {
	if err := c.init(ctx); err != nil {
		return "", err
	}
	out, err := c.client.AssociateAddress(ctx, &ec2.AssociateAddressInput{
		AllocationId: aws.String(allocationID), NetworkInterfaceId: aws.String(eni), PrivateIpAddress: aws.String(private),
	})
	if err != nil {
		return "", err
	}
	return aws.ToString(out.AssociationId), nil
}

// SetReverseDNS sets the reverse DNS of an Elastic IP to name.
func (c *EC2) SetReverseDNS(ctx context.Context, allocationID, name string) error {
	if err := c.init(ctx); err != nil {
		return err
	}
	_, err := c.client.ModifyAddressAttribute(ctx, &ec2.ModifyAddressAttributeInput{
		AllocationId: aws.String(allocationID), DomainName: aws.String(name),
	})
	return err
}

// The tags of the Elastic IPs Afluem allocates.
const (
	TagKey   = "afluem"
	TagValue = "sending"
	TagIPKey = "afluem-ip"
)

// ListAddresses returns the Elastic IPs tagged afluem=sending.
func (c *EC2) ListAddresses(ctx context.Context) ([]Address, error) {
	if err := c.init(ctx); err != nil {
		return nil, err
	}
	out, err := c.client.DescribeAddresses(ctx, &ec2.DescribeAddressesInput{
		Filters: []types.Filter{{Name: aws.String("tag:" + TagKey), Values: []string{TagValue}}},
	})
	if err != nil {
		return nil, err
	}
	addrs := make([]Address, 0, len(out.Addresses))
	for _, a := range out.Addresses {
		addr := Address{
			AllocationID: aws.ToString(a.AllocationId), Public: aws.ToString(a.PublicIp),
			Interface: aws.ToString(a.NetworkInterfaceId), Private: aws.ToString(a.PrivateIpAddress), AssociationID: aws.ToString(a.AssociationId),
		}
		for _, t := range a.Tags {
			if aws.ToString(t.Key) == TagIPKey {
				addr.IPID = aws.ToString(t.Value)
			}
		}
		addrs = append(addrs, addr)
	}
	return addrs, nil
}

// PrivateAddresses returns the secondary private addresses of eni.
func (c *EC2) PrivateAddresses(ctx context.Context, eni string) ([]string, error) {
	if err := c.init(ctx); err != nil {
		return nil, err
	}
	out, err := c.client.DescribeNetworkInterfaces(ctx, &ec2.DescribeNetworkInterfacesInput{NetworkInterfaceIds: []string{eni}})
	if err != nil {
		return nil, err
	}
	var addrs []string
	for _, n := range out.NetworkInterfaces {
		for _, p := range n.PrivateIpAddresses {
			if !aws.ToBool(p.Primary) {
				addrs = append(addrs, aws.ToString(p.PrivateIpAddress))
			}
		}
	}
	return addrs, nil
}

// ReverseDNS returns the reverse DNS record of an Elastic IP and whether a
// requested change is still pending.
func (c *EC2) ReverseDNS(ctx context.Context, allocationID string) (string, bool, error) {
	if err := c.init(ctx); err != nil {
		return "", false, err
	}
	out, err := c.client.DescribeAddressesAttribute(ctx, &ec2.DescribeAddressesAttributeInput{
		AllocationIds: []string{allocationID}, Attribute: types.AddressAttributeNameDomainName,
	})
	if err != nil {
		return "", false, err
	}
	if len(out.Addresses) == 0 {
		return "", false, nil
	}
	a := out.Addresses[0]
	pending := a.PtrRecordUpdate != nil && aws.ToString(a.PtrRecordUpdate.Status) == "PENDING"
	return strings.TrimSuffix(aws.ToString(a.PtrRecord), "."), pending, nil
}
