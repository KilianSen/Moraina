package health

import (
	"context"
	"errors"
	"runtime"
	"strconv"
	"time"

	"moraina/internal/elevate"

	"github.com/go-ole/go-ole"
	"github.com/go-ole/go-ole/oleutil"
)

// Windows' Storage Management API (the MSFT_* classes in WMI's
// root\Microsoft\Windows\Storage namespace) knows the physical disks behind
// a Storage Spaces virtual disk, which the OS hides otherwise, and Windows'
// own health verdict of every disk. Listing them works unelevated; the
// reliability counters (temperature, wear, power-on hours, uncorrected
// errors) are for administrators only and are asked for only elevated.
// Only queries are sent: no method that changes anything is called.

const (
	storageNamespace = `root\Microsoft\Windows\Storage`
	// wmiTimeout bounds one WMI conversation; a stuck one is left behind.
	wmiTimeout = 4 * time.Second // within ReadTimeout beside the native read and smartctl
	// wmiMaxMembers bounds the member disks taken from one virtual disk.
	wmiMaxMembers = 64
)

var errWMITimeout = errors.New("the storage management of Windows did not answer in time")

// physicalDiskProps are the MSFT_PhysicalDisk properties read, and
// reliabilityProps the MSFT_StorageReliabilityCounter ones.
var (
	physicalDiskProps = []string{"DeviceId", "FriendlyName", "SerialNumber", "FirmwareVersion", "MediaType", "BusType", "HealthStatus", "OperationalStatus", "Size"}
	reliabilityProps  = []string{"Temperature", "Wear", "PowerOnHours", "ReadErrorsUncorrected", "WriteErrorsUncorrected"}
)

// withWMI runs fn with a connection to the storage namespace, on a thread
// of its own with COM initialized, within ctx's deadline (and wmiTimeout).
func withWMI(ctx context.Context, fn func(svc *ole.IDispatch) error) error {
	ctx, cancel := context.WithTimeout(ctx, wmiTimeout)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		done <- wmiSession(fn)
	}()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		return errWMITimeout
	}
}

func wmiSession(fn func(svc *ole.IDispatch) error) error {
	if err := ole.CoInitializeEx(0, ole.COINIT_MULTITHREADED); err != nil {
		var oe *ole.OleError
		// S_FALSE: COM was already initialized on this thread.
		if !errors.As(err, &oe) || oe.Code() != 1 {
			return err
		}
	}
	defer ole.CoUninitialize()
	unknown, err := oleutil.CreateObject("WbemScripting.SWbemLocator")
	if err != nil {
		return err
	}
	defer unknown.Release()
	locator, err := unknown.QueryInterface(ole.IID_IDispatch)
	if err != nil {
		return err
	}
	defer locator.Release()
	svcV, err := oleutil.CallMethod(locator, "ConnectServer", nil, storageNamespace)
	if err != nil {
		return err
	}
	defer func() { _ = svcV.Clear() }()
	return fn(svcV.ToIDispatch())
}

// wmiEach calls fn for each object of an SWbemObjectSet.
func wmiEach(set *ole.IDispatch, fn func(item *ole.IDispatch) error) error {
	return oleutil.ForEach(set, func(v *ole.VARIANT) error {
		defer func() { _ = v.Clear() }()
		item := v.ToIDispatch()
		if item == nil {
			return nil
		}
		return fn(item)
	})
}

// wmiQuery runs a WQL query and calls fn for each object.
func wmiQuery(svc *ole.IDispatch, query string, fn func(item *ole.IDispatch) error) error {
	res, err := oleutil.CallMethod(svc, "ExecQuery", query)
	if err != nil {
		return err
	}
	defer func() { _ = res.Clear() }()
	return wmiEach(res.ToIDispatch(), fn)
}

// wmiAssociators calls fn for each object associated with item through
// the association class assoc (SWbemObject.Associators_).
func wmiAssociators(item *ole.IDispatch, assoc string, fn func(item *ole.IDispatch) error) error {
	res, err := oleutil.CallMethod(item, "Associators_", assoc)
	if err != nil {
		return err
	}
	defer func() { _ = res.Clear() }()
	return wmiEach(res.ToIDispatch(), fn)
}

// wmiProps reads the named properties of an object; those missing or
// null are left out.
func wmiProps(item *ole.IDispatch, names []string) map[string]any {
	m := make(map[string]any, len(names))
	for _, n := range names {
		v, err := oleutil.GetProperty(item, n)
		if err != nil {
			continue
		}
		var val any
		if v.VT&ole.VT_ARRAY != 0 {
			if a := v.ToArray(); a != nil {
				val = a.ToValueArray()
			}
		} else {
			val = v.Value()
		}
		_ = v.Clear()
		if val != nil {
			m[n] = val
		}
	}
	return m
}

// platformMembers finds the physical disks of a Storage Spaces virtual
// disk: MSFT_Disk (by number), its MSFT_VirtualDisk, that one's
// MSFT_PhysicalDisks.
func platformMembers(d Disk) []Disk {
	if d.Info.Bus != "Storage Spaces" {
		return nil
	}
	n, ok := diskNumber(d.Path)
	if !ok {
		return nil
	}
	var out []Disk
	_ = withWMI(context.Background(), func(svc *ole.IDispatch) error {
		q := "SELECT * FROM MSFT_Disk WHERE Number = " + strconv.FormatUint(uint64(n), 10)
		return wmiQuery(svc, q, func(disk *ole.IDispatch) error {
			return wmiAssociators(disk, "MSFT_VirtualDiskToDisk", func(vd *ole.IDispatch) error {
				name := wmiString(wmiProps(vd, []string{"FriendlyName"}), "FriendlyName")
				return wmiAssociators(vd, "MSFT_VirtualDiskToPhysicalDisk", func(pd *ole.IDispatch) error {
					if len(out) < wmiMaxMembers {
						if m, ok := spacesMemberProps(wmiProps(pd, physicalDiskProps), name); ok {
							out = append(out, m)
						}
					}
					return nil
				})
			})
		})
	})
	return out
}

// readPlatform adds what Windows' storage management knows of a disk the
// native reader got little from (behind a RAID or USB bridge, a Storage
// Spaces member): Windows' health verdict, and elevated its reliability
// counters.
func readPlatform(ctx context.Context, dev Device, h *Health) {
	if h.HasData() && dev.Member == "" {
		return
	}
	n, ok := diskNumber(dev.Path)
	if !ok {
		return
	}
	elevated := elevate.IsElevated()
	var disk, counters map[string]any
	var counterErr error
	err := withWMI(ctx, func(svc *ole.IDispatch) error {
		q := "SELECT * FROM MSFT_PhysicalDisk WHERE DeviceId = '" + strconv.FormatUint(uint64(n), 10) + "'"
		return wmiQuery(svc, q, func(pd *ole.IDispatch) error {
			if disk != nil {
				return nil
			}
			disk = wmiProps(pd, physicalDiskProps)
			if elevated {
				counterErr = wmiAssociators(pd, "MSFT_PhysicalDiskToStorageReliabilityCounter", func(rc *ole.IDispatch) error {
					counters = wmiProps(rc, reliabilityProps)
					return nil
				})
			}
			return nil
		})
	})
	if err != nil || disk == nil {
		return
	}
	applyPhysicalDisk(h, disk)
	if counters != nil {
		if applyReliability(h, counters) {
			h.method("storage-reliability-counter")
			if h.Source == SourceNone {
				h.Source = SourceNative
			}
		}
	} else if counterErr != nil {
		h.note("Windows' reliability counters could not be read: " + counterErr.Error())
	}
}
