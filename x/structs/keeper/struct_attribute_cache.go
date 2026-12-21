package keeper

import "structs/x/structs/types"


// attributeCache holds a single attribute value with change tracking.
type StructAttributeCache struct {
    CC              *CurrentContext
    StructAttributeId string
	Value           uint64
	Loaded          bool
	Changed         bool
	Deleted         bool
	terminal uint64 // Last mask before a shipped hull leaves live storage.
}


func (cache *StructAttributeCache) IsChanged() bool {
	return cache.Changed
}

func (cache *StructAttributeCache) ID() string {
	return cache.StructAttributeId
}

func (cache *StructAttributeCache) Commit() {
    if cache.Loaded && cache.Changed {
        cache.Changed = false
    	cache.CC.k.logger.Info("Updating Struct Attribute From Cache", "StructAttributeId", cache.StructAttributeId, "value", cache.Value)

        var err error
        if cache.Deleted {
            if cache.terminal != 0 {
                cache.CC.emitRequired(&types.EventStructAttribute{StructAttributeRecord: &types.StructAttributeRecord{AttributeId:cache.ID(), Value:cache.terminal}})
            }
            err = cache.CC.k.ClearStructAttribute(cache.CC.ctx, cache.StructAttributeId)
        } else {
            err = cache.CC.k.SetStructAttribute(cache.CC.ctx, cache.StructAttributeId, cache.Value)
        }
        if cache.CC.eventErr == nil { cache.CC.eventErr = err }
    }
}







