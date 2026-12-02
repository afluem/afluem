// Package ipstest fakes Amazon EC2 and DNS for the ips package.
package ipstest

import (
	"context"

	"errors"
	"fmt"
	"net"
	"slices"
	"sync"

	"github.com/afluem/afluem/internal/ips"
)

// Cloud is an in-memory EC2 with one network interface.
type Cloud struct {
	mu sync.Mutex
	// Fail makes the call of that name fail.
	Fail map[string]bool
	// Private, Allocated and Reverse are what the cloud holds: the
	// secondary private addresses, allocation ID to public address, and
	// allocation ID to reverse DNS name.
	Private   []string
	Allocated map[string]string
	Reverse   map[string]string
	// Tags and Associated hold each allocation's afluem-ip tag and the
	// private address it is associated with.
	Tags       map[string]string
	Associated map[string]string
	// Pending holds allocations whose reverse DNS change has not applied.
	Pending map[string]bool
	// Untagged holds allocations without afluem=sending; Elsewhere maps
	// allocations to another instance's interface.
	Untagged  map[string]bool
	Elsewhere map[string]string
	next      int
}

// New returns an empty cloud.
func New() *Cloud {
	return &Cloud{Fail: map[string]bool{}, Allocated: map[string]string{}, Reverse: map[string]string{}, Tags: map[string]string{}, Associated: map[string]string{}, Pending: map[string]bool{}, Untagged: map[string]bool{}, Elsewhere: map[string]string{}}
}

func (c *Cloud) fail(call string) error {
	if c.Fail[call] {
		return errors.New(call + " failed")
	}
	return nil
}

// NetworkInterface returns eni-1.
func (c *Cloud) NetworkInterface(context.Context) (string, error) {
	return "eni-1", c.fail("interface")
}

// AssignPrivateAddress adds 10.0.0.<n>.
func (c *Cloud) AssignPrivateAddress(context.Context, string) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.fail("assign"); err != nil {
		return "", err
	}
	c.next++
	a := fmt.Sprintf("10.0.0.%d", 10+c.next)
	c.Private = append(c.Private, a)
	return a, nil
}

// UnassignPrivateAddress removes address.
func (c *Cloud) UnassignPrivateAddress(_ context.Context, _, address string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.Private = slices.DeleteFunc(c.Private, func(a string) bool { return a == address })
	return nil
}

// AllocateAddress allocates 203.0.113.<n> tagged with ipID.
func (c *Cloud) AllocateAddress(_ context.Context, ipID string) (string, string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.fail("allocate"); err != nil {
		return "", "", err
	}
	c.next++
	id := fmt.Sprintf("eipalloc-%d", c.next)
	c.Allocated[id] = fmt.Sprintf("203.0.113.%d", 10+c.next)
	c.Tags[id] = ipID
	return id, c.Allocated[id], nil
}

// ReleaseAddress releases allocationID.
func (c *Cloud) ReleaseAddress(_ context.Context, allocationID string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.Allocated, allocationID)
	delete(c.Tags, allocationID)
	delete(c.Associated, allocationID)
	return nil
}

// AssociateAddress associates allocationID with private.
func (c *Cloud) AssociateAddress(_ context.Context, allocationID, _, private string) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.fail("associate"); err != nil {
		return "", err
	}
	c.Associated[allocationID] = private
	return "eipassoc-" + allocationID, nil
}

// ReverseDNS returns the name set for allocationID; it is pending while
// Pending holds the allocation.
func (c *Cloud) ReverseDNS(_ context.Context, allocationID string) (string, bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.Reverse[allocationID], c.Pending[allocationID], nil
}

// Foreign adds an Elastic IP that Afluem did not allocate, with or without
// the afluem=sending tag, and returns its allocation ID.
func (c *Cloud) Foreign(public string, tagged bool) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	id := "eipalloc-ext-" + public
	c.Allocated[id] = public
	c.Untagged[id] = !tagged
	return id
}

// ListAddresses returns every allocation.
func (c *Cloud) ListAddresses(context.Context) ([]ips.Address, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.fail("list"); err != nil {
		return nil, err
	}
	var out []ips.Address
	for id, public := range c.Allocated {
		a := ips.Address{AllocationID: id, Public: public, IPID: c.Tags[id], Tagged: !c.Untagged[id]}
		if p, ok := c.Associated[id]; ok {
			a.Interface, a.Private, a.AssociationID = "eni-1", p, "eipassoc-"+id
		}
		if eni, ok := c.Elsewhere[id]; ok {
			a.Interface, a.Private, a.AssociationID = eni, "10.0.9.9", "eipassoc-"+id
		}
		out = append(out, a)
	}
	return out, nil
}

// PrivateAddresses returns the secondary private addresses.
func (c *Cloud) PrivateAddresses(context.Context, string) ([]string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.Private), nil
}

// SetReverseDNS records name for allocationID.
func (c *Cloud) SetReverseDNS(_ context.Context, allocationID, name string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.fail("reverse"); err != nil {
		return err
	}
	c.Reverse[allocationID] = name
	return nil
}

// Resolver answers A lookups (name to addresses), PTR lookups (address to
// names) and TXT lookups (name to strings) from one map.
type Resolver map[string][]string

// LookupHost returns the addresses of name.
func (r Resolver) LookupHost(_ context.Context, name string) ([]string, error) {
	if a, ok := r[name]; ok {
		return a, nil
	}
	return nil, &net.DNSError{Err: "no such host", Name: name, IsNotFound: true}
}

// LookupTXT returns the TXT strings of name.
func (r Resolver) LookupTXT(_ context.Context, name string) ([]string, error) {
	if t, ok := r[name]; ok {
		return t, nil
	}
	return nil, &net.DNSError{Err: "no such host", Name: name, IsNotFound: true}
}

// LookupAddr returns the names of address.
func (r Resolver) LookupAddr(_ context.Context, address string) ([]string, error) {
	if n, ok := r[address]; ok {
		return n, nil
	}
	return nil, &net.DNSError{Err: "no such host", Name: address, IsNotFound: true}
}
