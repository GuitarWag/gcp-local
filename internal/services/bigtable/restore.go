package bigtable

import (
	"context"

	btapb "cloud.google.com/go/bigtable/admin/apiv2/adminpb"
	longrunningpb "cloud.google.com/go/longrunning/autogen/longrunningpb"
	"google.golang.org/grpc/codes"
	"google.golang.org/protobuf/proto"
)

// RestoreTable restores a backup into a fresh table. The source table's
// column families and rows are copied when the source still exists; when the
// source is gone, the table is created empty. The restored table inherits no
// other configuration.
func (a *adminServer) RestoreTable(_ context.Context, req *btapb.RestoreTableRequest) (*longrunningpb.Operation, error) {
	a.svc.mu.Lock()
	defer a.svc.mu.Unlock()
	parent := req.GetParent()
	if !validInstanceParent(parent) {
		return nil, errInvalidArgument("parent must be of the form projects/<project>/instances/<instance>")
	}
	tableID := req.GetTableId()
	if tableID == "" {
		return nil, errInvalidArgument("table_id is required")
	}
	sourceName := req.GetBackup()
	if sourceName == "" {
		return nil, errInvalidArgument("source backup is required")
	}
	src, err := a.svc.loadBackup(sourceName)
	if err != nil {
		return nil, err
	}
	targetName := parent + "/tables/" + tableID
	if _, err := a.svc.loadTable(targetName); err == nil {
		return nil, statusErrorf(codes.FailedPrecondition, "table %q already exists", targetName)
	} else if err != nil && !isNotFound(err) {
		return nil, err
	}
	target, err := a.buildRestoredTable(targetName, src)
	if err != nil {
		return nil, err
	}
	if err := a.svc.saveTable(target); err != nil {
		return nil, statusErrorf(codes.Internal, "persist table: %v", err)
	}
	metadata := &btapb.RestoreTableMetadata{
		Name:       targetName,
		SourceType: btapb.RestoreSourceType_BACKUP,
		SourceInfo: &btapb.RestoreTableMetadata_BackupInfo{
			BackupInfo: &btapb.BackupInfo{Backup: sourceName},
		},
	}
	return a.backupLRO(targetName, "restore", adminTableProto(target), metadata, microsNow())
}

// buildRestoredTable builds the fresh restored table record.
func (a *adminServer) buildRestoredTable(targetName string, src *backupRecord) (*table, error) {
	t := &table{meta: tableMeta{
		Name:     targetName,
		Families: map[string]*familyMeta{},
		RestoreInfo: &btapb.RestoreInfo{
			SourceType: btapb.RestoreSourceType_BACKUP,
			SourceInfo: &btapb.RestoreInfo_BackupInfo{
				BackupInfo: &btapb.BackupInfo{Backup: src.Name},
			},
		},
	}}
	srcTable, err := a.svc.loadTable(src.SourceTable)
	if err != nil {
		if isNotFound(err) {
			return t, nil
		}
		return nil, statusErrorf(codes.Internal, "restore source table: %v", err)
	}
	srcMeta := srcTable.meta
	t.meta.Families = copyFamilies(srcMeta.Families, targetName)
	var maxOrder uint64
	for _, fm := range t.meta.Families {
		if fm.Order > maxOrder {
			maxOrder = fm.Order
		}
	}
	if len(t.meta.Families) > 0 {
		t.meta.Counter = maxOrder + 1
	}
	keys, err := a.svc.rowKeys(src.SourceTable)
	if err != nil {
		return nil, statusErrorf(codes.Internal, "restore row keys: %v", err)
	}
	for _, key := range keys {
		r, err := a.svc.loadRow(src.SourceTable, key)
		if err != nil {
			return nil, statusErrorf(codes.Internal, "restore row %q: %v", key, err)
		}
		if r == nil {
			continue
		}
		if err := a.svc.saveRow(targetName, r); err != nil {
			return nil, statusErrorf(codes.Internal, "restore row %q: %v", key, err)
		}
	}
	return t, nil
}

// copyFamilies deep-copies column-family metadata into the fresh target table.
func copyFamilies(in map[string]*familyMeta, targetTable string) map[string]*familyMeta {
	out := make(map[string]*familyMeta, len(in))
	for id, fm := range in {
		cp := &familyMeta{
			Name:  targetTable + "/columnFamilies/" + id,
			Order: fm.Order,
		}
		if fm.Gc != nil {
			if gc, ok := proto.Clone(fm.Gc).(*btapb.GcRule); ok {
				cp.Gc = gc
			}
		}
		if fm.Value != nil {
			if value, ok := proto.Clone(fm.Value).(*btapb.Type); ok {
				cp.Value = value
			}
		}
		out[id] = cp
	}
	return out
}
