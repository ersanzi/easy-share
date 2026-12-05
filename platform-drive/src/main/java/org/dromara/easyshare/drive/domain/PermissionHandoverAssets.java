package org.dromara.easyshare.drive.domain;

/** 仅控制面已登记资产的计数，不代表对象存储盘点或可移交性。 */
public record PermissionHandoverAssets(long personalActiveFiles, long personalRecycledFiles,
    long personalRegisteredBytes, long sharedUploadedFiles, long explicitSpaceGrants, long explicitFileGrants) {}
