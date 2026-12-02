package interfaces

import (
	"context"
	"os"
	"testing"

	"github.com/browningluke/opnsense-go/pkg/api"
)

func TestAssignment(t *testing.T) {
	opnsense_url := os.Getenv("OPNSENSE_URI")
	opnsense_key := os.Getenv("OPNSENSE_API_KEY")
	opnsense_secret := os.Getenv("OPNSENSE_API_SECRET")

	api_client := api.NewClient(api.Options{
		Uri:           opnsense_url,
		APIKey:        opnsense_key,
		APISecret:     opnsense_secret,
		AllowInsecure: true,
		MaxBackoff:    30,
		MinBackoff:    1,
		MaxRetries:    4,
	})

	controller := Controller{
		Api: api_client,
	}
	ctx := context.Background()

	// Assign a loopback created for the test, so no existing interface is touched
	loopbackKey, err := controller.AddLoopback(ctx, &Loopback{Description: "Test Assignment"})
	if err != nil {
		t.Fatalf("Failed to add loopback: %v", err)
	}
	t.Logf("Added loopback with key: %s", loopbackKey)
	// Cleanups run in reverse order: the assignment is deleted before its loopback, even if the test fails or is skipped midway
	t.Cleanup(func() {
		if err := controller.DeleteLoopback(ctx, loopbackKey); err != nil {
			t.Errorf("Failed to delete loopback: %v", err)
			return
		}
		t.Logf("Deleted loopback with key: %s", loopbackKey)
	})

	loopback, err := controller.GetLoopback(ctx, loopbackKey)
	if err != nil {
		t.Fatalf("Failed to get loopback: %v", err)
	}
	device := "lo" + loopback.DeviceID

	assignment := &Assignment{
		Device:      api.SelectedMap(device),
		Description: "testassignment",
		Lock:        "0",
		Enable:      "1",
		Type4:       "staticv4",
		IPAddr:      "192.0.2.1/32",
		BlockPriv:   "0",
		BlockBogons: "0",
	}

	_, err = controller.AddAssignment(ctx, assignment)
	if err != nil {
		t.Fatalf("Failed to add assignment: %v", err)
	}

	// The assignment is identified by its interface name (optN), found by device
	rows, err := controller.AssignmentsSearch(ctx)
	if err != nil {
		t.Fatalf("Failed to search assignments: %v", err)
	}
	key := ""
	for _, row := range rows.Rows {
		if row.Device == device {
			key = row.Identifier
		}
	}
	if key == "" {
		t.Fatalf("No assignment found for device %s", device)
	}
	t.Logf("Added assignment with key: %s", key)
	t.Cleanup(func() {
		if err := controller.DeleteAssignment(ctx, key); err != nil {
			t.Errorf("Failed to delete assignment: %v", err)
			return
		}
		t.Logf("Deleted assignment with key: %s", key)
	})

	retrievedAssignment, err := controller.GetAssignment(ctx, key)
	if err != nil {
		t.Fatalf("Failed to get assignment: %v", err)
	}
	t.Logf("Retrieved assignment: %+v", retrievedAssignment)
	// Before OPNsense 26.7.6 the assignment API only knows if, descr and lock: the IP configuration fields are ignored and come back empty
	if retrievedAssignment.Enable == "" {
		t.Skip("assignment IP configuration fields require OPNsense 26.7.6 or later")
	}
	if retrievedAssignment.Device != assignment.Device {
		t.Errorf("Retrieved assignment device does not match: got %s, want %s", retrievedAssignment.Device, assignment.Device)
	}
	if retrievedAssignment.Description != assignment.Description {
		t.Errorf("Retrieved assignment description does not match: got %s, want %s", retrievedAssignment.Description, assignment.Description)
	}
	if retrievedAssignment.Enable != assignment.Enable {
		t.Errorf("Retrieved assignment enable does not match: got %s, want %s", retrievedAssignment.Enable, assignment.Enable)
	}
	if retrievedAssignment.Type4 != assignment.Type4 {
		t.Errorf("Retrieved assignment type4 does not match: got %s, want %s", retrievedAssignment.Type4, assignment.Type4)
	}
	if retrievedAssignment.IPAddr != assignment.IPAddr {
		t.Errorf("Retrieved assignment ipaddr does not match: got %s, want %s", retrievedAssignment.IPAddr, assignment.IPAddr)
	}
	if retrievedAssignment.BlockBogons != assignment.BlockBogons {
		t.Errorf("Retrieved assignment blockbogons does not match: got %s, want %s", retrievedAssignment.BlockBogons, assignment.BlockBogons)
	}

	retrievedAssignment.Enable = "0"
	retrievedAssignment.IPAddr = "192.0.2.2/32"
	retrievedAssignment.BlockBogons = "1"
	err = controller.UpdateAssignment(ctx, key, retrievedAssignment)
	if err != nil {
		t.Fatalf("Failed to update assignment: %v", err)
	}

	updatedAssignment, err := controller.GetAssignment(ctx, key)
	if err != nil {
		t.Fatalf("Failed to get updated assignment: %v", err)
	}
	if updatedAssignment.Enable != "0" {
		t.Errorf("Updated assignment enable does not match: got %s", updatedAssignment.Enable)
	}
	if updatedAssignment.IPAddr != "192.0.2.2/32" {
		t.Errorf("Updated assignment ipaddr does not match: got %s", updatedAssignment.IPAddr)
	}
	if updatedAssignment.BlockBogons != "1" {
		t.Errorf("Updated assignment blockbogons does not match: got %s", updatedAssignment.BlockBogons)
	}

	// An update that leaves the IP fields empty (e.g. a caller that only knows if, descr and lock) must keep the IP configuration
	err = controller.UpdateAssignment(ctx, key, &Assignment{Device: assignment.Device, Description: "testassignmentrenamed", Lock: "0"})
	if err != nil {
		t.Fatalf("Failed to update assignment without IP fields: %v", err)
	}

	renamedAssignment, err := controller.GetAssignment(ctx, key)
	if err != nil {
		t.Fatalf("Failed to get renamed assignment: %v", err)
	}
	if renamedAssignment.Description != "testassignmentrenamed" {
		t.Errorf("Renamed assignment description does not match: got %s", renamedAssignment.Description)
	}
	if renamedAssignment.Enable != "0" || renamedAssignment.Type4 != "staticv4" || renamedAssignment.IPAddr != "192.0.2.2/32" || renamedAssignment.BlockBogons != "1" {
		t.Errorf("Update without IP fields changed the IP configuration: got %+v", renamedAssignment)
	}
}
