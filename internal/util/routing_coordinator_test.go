package util

import (
	"errors"
	"net"
	"os"
	"sync"
	"testing"
	"time"
)

func TestRoutingCoordinatorRecoversCommittedSnapshot(t *testing.T) {
	SetHomeOverride(t.TempDir())
	state := committedRoutingState()
	state.PreviousGeneration = state.Generation - 1
	if err := publishCommittedForCoordinatorTest(state); err != nil {
		t.Fatal(err)
	}
	coordinator, err := NewRoutingCoordinator(time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	defer coordinator.Close()
	snapshot, ok := coordinator.Current()
	if !ok {
		t.Fatal("missing recovered snapshot")
	}
	selection, err := snapshot.ResolveRequest(RouteRequest{Credential: "route." + testRoutingToken, Protocol: "openai-chat", Method: "POST", Path: "/v1/chat/completions"}, func(RouteSelection) bool { return true })
	if err != nil || selection.Generation != state.Generation {
		t.Fatalf("selection = %+v, err = %v", selection, err)
	}
}

func TestRoutingCoordinatorOwnsMultipleLanesAndExactLease(t *testing.T) {
	SetHomeOverride(t.TempDir())
	state := committedRoutingState()
	state.PreviousGeneration = state.Generation - 1
	secondToken := "AgMEBQYHCAkKCwwNDg8QERITFBUWFxgZGhscHR4fICE"
	state.Lanes = append(state.Lanes, LaneBinding{ID: "lane-2", InstanceNonce: "instance-2", ProviderInstanceID: "provider-2", Protocol: "openai-responses", UpstreamID: "upstream-2", Listener: "127.0.0.1:38789", Port: 38789, Generation: state.Generation, CoordinatorNonce: state.CoordinatorNonce, Ready: true})
	state.Routes = append(state.Routes, RouteBinding{ID: "route-2", Token: secondToken, ProfileID: "profile-2", SurfaceID: "opencode", ProviderInstanceID: "provider-2", Protocol: "openai-responses", LaneID: "lane-2", LaneInstanceNonce: "instance-2", CoordinatorNonce: state.CoordinatorNonce, UpstreamID: "upstream-2", ConfigFingerprint: "abcdefabcdefabcdefabcdefabcdefabcdefabcdefabcdefabcdefabcdefabce", Generation: state.Generation})
	if err := publishCommittedForCoordinatorTest(state); err != nil {
		t.Fatal(err)
	}
	coordinator, err := NewRoutingCoordinator(time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	defer coordinator.Close()
	first, err := coordinator.Acquire(state, state.Lanes[0])
	if err != nil {
		t.Fatal(err)
	}
	second, err := coordinator.Acquire(state, state.Lanes[1])
	if err != nil {
		t.Fatal(err)
	}
	if first.LaneID == second.LaneID {
		t.Fatal("multiple lanes shared lease identity")
	}
	forged := first
	forged.ExpiresAt = time.Now().UTC().Add(time.Hour).Format(time.RFC3339Nano)
	if _, err := coordinator.Renew(forged); err == nil {
		t.Fatal("forged coordinator lease renewed")
	}
	if err := coordinator.Release(first); err != nil {
		t.Fatal(err)
	}
	if err := coordinator.Release(second); err != nil {
		t.Fatal(err)
	}
}

func TestRoutingCoordinatorCloseAllowsImmediateRestart(t *testing.T) {
	SetHomeOverride(t.TempDir())
	state := committedRoutingState()
	state.PreviousGeneration = state.Generation - 1
	if err := publishCommittedForCoordinatorTest(state); err != nil {
		t.Fatal(err)
	}
	first, err := NewRoutingCoordinator(time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := first.Acquire(state, state.Lanes[0]); err != nil {
		t.Fatal(err)
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	second, err := NewRoutingCoordinator(time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	if _, err := second.Acquire(state, state.Lanes[0]); err != nil {
		t.Fatal(err)
	}
}

func TestRoutingCoordinatorTakesOverOnlyDeadOwner(t *testing.T) {
	SetHomeOverride(t.TempDir())
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	state := committedRoutingState()
	state.PreviousGeneration = state.Generation - 1
	state.Lanes[0].Listener = listener.Addr().String()
	state.Lanes[0].Port = listener.Addr().(*net.TCPAddr).Port
	if err := publishCommittedForCoordinatorTest(state); err != nil {
		t.Fatal(err)
	}
	first, err := NewRoutingCoordinator(time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if second, err := NewRoutingCoordinator(time.Minute); err == nil {
		_ = second.Close()
		t.Fatal("took over an owner that has no lanes yet")
	}
	if _, err := first.Acquire(state, state.Lanes[0]); err != nil {
		t.Fatal(err)
	}
	if second, err := NewRoutingCoordinator(time.Minute); err == nil {
		_ = second.Close()
		t.Fatal("took over an owner that is still listening")
	}
	first.fence()
	_ = listener.Close()
	second, err := NewRoutingCoordinator(time.Minute)
	if err != nil {
		t.Fatalf("dead owner blocked restart: %v", err)
	}
	defer second.Close()
	if _, err := second.Acquire(state, state.Lanes[0]); err != nil {
		t.Fatal(err)
	}
}

func TestRoutingCoordinatorHeartbeatRenewsEmptyLeaseSet(t *testing.T) {
	SetHomeOverride(t.TempDir())
	state := committedRoutingState()
	state.PreviousGeneration = state.Generation - 1
	if err := publishCommittedForCoordinatorTest(state); err != nil {
		t.Fatal(err)
	}
	coordinator, err := NewRoutingCoordinator(3 * time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer coordinator.Close()
	start := time.Now()
	for time.Since(start) < 4*time.Second {
		if !routingCoordinatorOwned(coordinator.nonce, coordinator.owner) {
			t.Fatal("empty lease set stopped coordinator heartbeat")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestRoutingCoordinatorHeartbeatSurvivesTransientRenewalError(t *testing.T) {
	SetHomeOverride(t.TempDir())
	state := committedRoutingState()
	state.PreviousGeneration = state.Generation - 1
	if err := publishCommittedForCoordinatorTest(state); err != nil {
		t.Fatal(err)
	}
	coordinator, err := NewRoutingCoordinator(3 * time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer coordinator.Close()
	if err := os.WriteFile(RoutingLeasePath(), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if !coordinator.active.Load() {
			t.Fatal("transient renewal error fenced the coordinator")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !coordinator.active.Load() {
		t.Fatal("transient renewal error fenced the coordinator")
	}
}

func TestRoutingCoordinatorHeartbeatResurrectsExpiredOwnClaim(t *testing.T) {
	SetHomeOverride(t.TempDir())
	state := committedRoutingState()
	state.PreviousGeneration = state.Generation - 1
	if err := publishCommittedForCoordinatorTest(state); err != nil {
		t.Fatal(err)
	}
	coordinator, err := NewRoutingCoordinator(3 * time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer coordinator.Close()
	routingStoreMu.Lock()
	release, err := acquireRoutingStoreLock()
	if err != nil {
		routingStoreMu.Unlock()
		t.Fatal(err)
	}
	claim, err := readRoutingOwnershipUnlocked()
	if err != nil {
		release()
		routingStoreMu.Unlock()
		t.Fatal(err)
	}
	claim.ExpiresAt = time.Now().UTC().Add(-time.Minute).Format(time.RFC3339Nano)
	for i := range claim.Leases {
		claim.Leases[i].ExpiresAt = claim.ExpiresAt
	}
	err = writeRoutingOwnershipUnlocked(claim)
	release()
	routingStoreMu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	resurrected := false
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if routingCoordinatorOwned(coordinator.nonce, coordinator.owner) {
			resurrected = true
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if !coordinator.active.Load() {
		t.Fatal("expired own claim fenced the coordinator")
	}
	if !resurrected {
		t.Fatal("expired own claim was not resurrected by the heartbeat")
	}
}

func TestRoutingCoordinatorCloseRetriesTransientCleanup(t *testing.T) {
	SetHomeOverride(t.TempDir())
	state := committedRoutingState()
	state.PreviousGeneration = state.Generation - 1
	if err := publishCommittedForCoordinatorTest(state); err != nil {
		t.Fatal(err)
	}
	coordinator, err := NewRoutingCoordinator(time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(RoutingLeasePath(), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := coordinator.Close(); err == nil {
		t.Fatal("Close ignored transient ownership failure")
	}
	ownership := routingOwnershipFile{Version: RoutingStateVersion, CoordinatorNonce: coordinator.nonce, OwnerNonce: coordinator.owner, ExpiresAt: time.Now().UTC().Add(time.Minute).Format(time.RFC3339Nano)}
	if err := writeRoutingOwnershipUnlocked(ownership); err != nil {
		t.Fatal(err)
	}
	if err := coordinator.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestRoutingCoordinatorFencesAfterOwnershipTakeover(t *testing.T) {
	SetHomeOverride(t.TempDir())
	state := committedRoutingState()
	state.PreviousGeneration = state.Generation - 1
	if err := publishCommittedForCoordinatorTest(state); err != nil {
		t.Fatal(err)
	}
	coordinator, err := NewRoutingCoordinator(3 * time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = coordinator.Close() })
	lease, err := coordinator.Acquire(state, state.Lanes[0])
	if err != nil {
		t.Fatal(err)
	}
	routingStoreMu.Lock()
	release, err := acquireRoutingStoreLock()
	if err != nil {
		routingStoreMu.Unlock()
		t.Fatal(err)
	}
	claim, err := readRoutingOwnershipUnlocked()
	if err != nil {
		release()
		routingStoreMu.Unlock()
		t.Fatal(err)
	}
	claim.OwnerNonce, err = NewRoutingToken()
	if err != nil {
		release()
		routingStoreMu.Unlock()
		t.Fatal(err)
	}
	claim.ExpiresAt = time.Now().UTC().Add(time.Minute).Format(time.RFC3339Nano)
	claim.Leases[0].ExpiresAt = claim.ExpiresAt
	err = writeRoutingOwnershipUnlocked(claim)
	release()
	routingStoreMu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for coordinator.active.Load() && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if coordinator.active.Load() {
		t.Fatal("coordinator did not fence after ownership takeover")
	}
	select {
	case <-coordinator.ctx.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("fencing did not cancel dispatch context")
	}
	_ = lease
}

func TestRoutingCoordinatorConcurrentAuthorizeAndClose(t *testing.T) {
	SetHomeOverride(t.TempDir())
	state := committedRoutingState()
	state.PreviousGeneration = state.Generation - 1
	if err := publishCommittedForCoordinatorTest(state); err != nil {
		t.Fatal(err)
	}
	coordinator, err := NewRoutingCoordinator(time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := coordinator.Acquire(state, state.Lanes[0]); err != nil {
		t.Fatal(err)
	}
	selection, err := resolveRoute(state, "route."+testRoutingToken, "openai-chat")
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _ = coordinator.Authorize(selection)
		}()
	}
	if err := coordinator.Close(); err != nil {
		t.Fatal(err)
	}
	wg.Wait()
	if _, err := coordinator.Authorize(selection); err == nil {
		t.Fatal("authorization succeeded after Close")
	}
}

func TestRoutingCoordinatorCloseIsSafeDuringHeartbeat(t *testing.T) {
	SetHomeOverride(t.TempDir())
	state := committedRoutingState()
	state.PreviousGeneration = state.Generation - 1
	if err := publishCommittedForCoordinatorTest(state); err != nil {
		t.Fatal(err)
	}
	coordinator, err := NewRoutingCoordinator(3 * time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := coordinator.Acquire(state, state.Lanes[0]); err != nil {
		t.Fatal(err)
	}
	time.Sleep(5 * time.Millisecond)
	if err := coordinator.Close(); err != nil {
		t.Fatal(err)
	}
	if err := coordinator.Close(); err != nil {
		t.Fatal(err)
	}
	if routingCoordinatorOwned(coordinator.nonce, coordinator.owner) {
		t.Fatal("coordinator claim survived repeated Close")
	}
}

func TestRoutingCoordinatorRejectsLeaseAfterPublishedGenerationChanges(t *testing.T) {
	SetHomeOverride(t.TempDir())
	state := committedRoutingState()
	state.PreviousGeneration = state.Generation - 1
	if err := publishCommittedForCoordinatorTest(state); err != nil {
		t.Fatal(err)
	}
	coordinator, err := NewRoutingCoordinator(time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	defer coordinator.Close()
	lease, err := coordinator.Acquire(state, state.Lanes[0])
	if err != nil {
		t.Fatal(err)
	}
	next := state
	next.Generation++
	next.PreviousGeneration = state.Generation
	next.State = RoutingStatePreparing
	next.CommitNonce = ""
	next.Lanes = append([]LaneBinding(nil), state.Lanes...)
	next.Lanes[0].Generation = next.Generation
	next.Lanes[0].Ready = false
	next.Routes = append([]RouteBinding(nil), state.Routes...)
	next.Routes[0].Generation = next.Generation
	next.Routes[0].Revoked = true
	next.Routes[0].RevokedGeneration = next.Generation
	if err := coordinator.Publish(next); err != nil {
		t.Fatal(err)
	}
	selection := RouteSelection{LaneID: lease.LaneID, LaneInstanceNonce: lease.LaneInstanceNonce, CoordinatorNonce: lease.CoordinatorNonce, Listener: lease.Listener, Generation: lease.Generation, LeaseNonce: lease.LeaseNonce}
	if _, err := coordinator.Authorize(selection); err == nil {
		t.Fatal("stale lease authorized after generation publication")
	}
}

func TestRoutingCoordinatorRenewsSoonAfterClockJumps(t *testing.T) {
	t.Cleanup(func() { SetHomeOverride("") })
	for name, shift := range map[string]time.Duration{"sleep": -time.Hour, "clock set back": time.Hour} {
		t.Run(name, func(t *testing.T) {
			SetHomeOverride(t.TempDir())
			state := committedRoutingState()
			state.PreviousGeneration = state.Generation - 1
			if err := publishCommittedForCoordinatorTest(state); err != nil {
				t.Fatal(err)
			}
			coordinator, err := NewRoutingCoordinator(30 * time.Second)
			if err != nil {
				t.Fatal(err)
			}
			defer coordinator.Close()
			lease, err := coordinator.Acquire(state, state.Lanes[0])
			if err != nil {
				t.Fatal(err)
			}
			authorize := func() error {
				_, err := coordinator.Authorize(RouteSelection{LaneID: lease.LaneID, LaneInstanceNonce: lease.LaneInstanceNonce, CoordinatorNonce: lease.CoordinatorNonce, Listener: lease.Listener, Generation: lease.Generation, LeaseNonce: lease.LeaseNonce})
				return err
			}
			jump := func() error {
				coordinator.closeMu.Lock()
				defer coordinator.closeMu.Unlock()
				claim, err := readRoutingOwnershipUnlocked()
				if err != nil {
					return err
				}
				coordinator.renewedAt = coordinator.renewedAt.Add(shift)
				lease.ExpiresAt = time.Now().UTC().Add(-time.Minute).Format(time.RFC3339Nano)
				claim.ExpiresAt = coordinator.renewedAt.UTC().Add(coordinator.leaseTTL).Format(time.RFC3339Nano)
				claim.Leases = []RoutingLease{lease}
				if err := writeRoutingOwnershipUnlocked(claim); err != nil {
					return err
				}
				coordinator.mu.Lock()
				coordinator.leases[lease.LaneID] = lease
				coordinator.mu.Unlock()
				if authorize() == nil {
					return errors.New("expired lease authorized")
				}
				return nil
			}
			if err := jump(); err != nil {
				t.Fatal(err)
			}
			for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
				if err = authorize(); err == nil {
					return
				}
			}
			t.Fatalf("lease not renewed: %v", err)
		})
	}
}

func TestRoutingCoordinatorKeepsServingAfterFailedReplace(t *testing.T) {
	t.Cleanup(func() { SetHomeOverride(""); SetWriteFileOverride(nil) })
	first := committedRoutingState()
	first.PreviousGeneration = first.Generation - 1
	second := first.Lanes[0]
	second.ID, second.InstanceNonce, second.ProviderInstanceID, second.UpstreamID = "lane-2", "instance-2", "provider-2", "upstream-2"
	second.Listener, second.Port = "127.0.0.1:38789", 38789
	secondRoute := first.Routes[0]
	secondRoute.ID, secondRoute.Token = "route-2", "AgMEBQYHCAkKCwwNDg8QERITFBUWFxgZGhscHR4fICE"
	secondRoute.LaneID, secondRoute.LaneInstanceNonce, secondRoute.ProviderInstanceID, secondRoute.UpstreamID = second.ID, second.InstanceNonce, second.ProviderInstanceID, second.UpstreamID
	statesAfter := func(generation uint64) (RoutingState, RoutingState) {
		build := func(state string, commit string, previous uint64) RoutingState {
			next := first
			next.State, next.CommitNonce, next.PreviousGeneration, next.Generation = state, commit, previous, previous+1
			next.Lanes = []LaneBinding{first.Lanes[0], second}
			next.Routes = []RouteBinding{first.Routes[0], secondRoute}
			for i := range next.Lanes {
				next.Lanes[i].Generation, next.Lanes[i].Ready = next.Generation, commit != ""
				next.Routes[i].Generation, next.Routes[i].Revoked = next.Generation, commit == ""
				if commit == "" {
					next.Routes[i].RevokedGeneration = next.Generation
				}
			}
			return next
		}
		return build(RoutingStatePreparing, "", generation), build(RoutingStateCommitted, "commit-2", generation+1)
	}
	authorize := func(coordinator *RoutingCoordinator, route RouteBinding) error {
		_, _, err := coordinator.ResolveAndAuthorize(RouteRequest{Credential: route.ID + "." + route.Token, Protocol: route.Protocol, Method: "POST", Path: "/v1/chat/completions"})
		return err
	}

	for failAt := 1; ; failAt++ {
		SetWriteFileOverride(nil)
		SetHomeOverride(t.TempDir())
		if err := publishCommittedForCoordinatorTest(first); err != nil {
			t.Fatal(err)
		}
		coordinator, err := NewRoutingCoordinator(time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		lease, err := coordinator.Acquire(first, first.Lanes[0])
		if err != nil {
			t.Fatal(err)
		}
		writes := 0
		SetWriteFileOverride(func(path, content string) error {
			if writes++; writes == failAt {
				return errors.New("disk full")
			}
			return writeFileAtomic(path, content, 0o600)
		})
		preparing, committed := statesAfter(first.Generation)
		err = coordinator.Replace(preparing, committed)
		if err == nil {
			_ = coordinator.Close()
			if failAt < 4 {
				t.Fatalf("Replace succeeded with write %d failing", failAt)
			}
			return
		}
		if err := authorize(coordinator, first.Routes[0]); err != nil {
			t.Errorf("write %d failed: old route: %v", failAt, err)
		}
		if _, err := coordinator.Renew(lease); err != nil {
			t.Errorf("write %d failed: renew old lease: %v", failAt, err)
		}
		saved, err := ReadRoutingState()
		if err != nil {
			t.Fatal(err)
		}
		if err := coordinator.Replace(statesAfter(saved.Generation)); err != nil {
			t.Errorf("write %d failed: retry: %v", failAt, err)
		} else if err := errors.Join(authorize(coordinator, first.Routes[0]), authorize(coordinator, secondRoute)); err != nil {
			t.Errorf("write %d failed: routes after retry: %v", failAt, err)
		}
		_ = coordinator.Close()
	}
}

func publishCommittedForCoordinatorTest(state RoutingState) error {
	preparing := RoutingState{Version: RoutingStateVersion, Generation: state.Generation - 1, State: RoutingStatePreparing, CoordinatorNonce: state.CoordinatorNonce}
	if err := PublishRoutingState(preparing); err != nil {
		return err
	}
	return PublishRoutingState(state)
}
