export namespace account {

	export class AdminMember {
	    userId: string;
	    userName: string;
	    nickName: string;
	    deptId?: string;
	    deptName: string;
	    status: string;
	    knowledge: boolean;
	    meeting: boolean;
	    drive: boolean;
	    shared: boolean;
	    plugin: boolean;
	    roleIds: string[];
	    roleNames: string[];
	    adminScope: string;

	    static createFrom(source: any = {}) {
	        return new AdminMember(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.userId = source["userId"];
	        this.userName = source["userName"];
	        this.nickName = source["nickName"];
	        this.deptId = source["deptId"];
	        this.deptName = source["deptName"];
	        this.status = source["status"];
	        this.knowledge = source["knowledge"];
	        this.meeting = source["meeting"];
	        this.drive = source["drive"];
	        this.shared = source["shared"];
	        this.plugin = source["plugin"];
	        this.roleIds = source["roleIds"];
	        this.roleNames = source["roleNames"];
	        this.adminScope = source["adminScope"];
	    }
	}
	export class AdminRole {
	    roleId?: string;
	    adminScope: string;
	    scopeDeptIds?: string[];
	    roleName: string;
	    knowledge: boolean;
	    meeting: boolean;
	    drive: boolean;
	    shared: boolean;
	    plugin: boolean;
	    memberCount?: number;

	    static createFrom(source: any = {}) {
	        return new AdminRole(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.roleId = source["roleId"];
	        this.adminScope = source["adminScope"];
	        this.scopeDeptIds = source["scopeDeptIds"];
	        this.roleName = source["roleName"];
	        this.knowledge = source["knowledge"];
	        this.meeting = source["meeting"];
	        this.drive = source["drive"];
	        this.shared = source["shared"];
	        this.plugin = source["plugin"];
	        this.memberCount = source["memberCount"];
	    }
	}
	export class AiConfig {
	    llmBaseUrl: string;
	    llmModel: string;
	    apiKeySet: boolean;
	    apiKeyMasked: string;
	    embeddingBaseUrl: string;
	    embeddingModel: string;
	    embeddingDim?: number;
	    embeddingApiKeySet: boolean;
	    embeddingApiKeyMasked: string;
	    rerankBaseUrl: string;
	    rerankModel: string;
	    rerankApiKeySet: boolean;
	    rerankApiKeyMasked: string;
	    asrEnabled?: boolean;
	    asrSpeakerEnabled?: boolean;
	    pushed: boolean;
	    pushError: string;

	    static createFrom(source: any = {}) {
	        return new AiConfig(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.llmBaseUrl = source["llmBaseUrl"];
	        this.llmModel = source["llmModel"];
	        this.apiKeySet = source["apiKeySet"];
	        this.apiKeyMasked = source["apiKeyMasked"];
	        this.embeddingBaseUrl = source["embeddingBaseUrl"];
	        this.embeddingModel = source["embeddingModel"];
	        this.embeddingDim = source["embeddingDim"];
	        this.embeddingApiKeySet = source["embeddingApiKeySet"];
	        this.embeddingApiKeyMasked = source["embeddingApiKeyMasked"];
	        this.rerankBaseUrl = source["rerankBaseUrl"];
	        this.rerankModel = source["rerankModel"];
	        this.rerankApiKeySet = source["rerankApiKeySet"];
	        this.rerankApiKeyMasked = source["rerankApiKeyMasked"];
	        this.asrEnabled = source["asrEnabled"];
	        this.asrSpeakerEnabled = source["asrSpeakerEnabled"];
	        this.pushed = source["pushed"];
	        this.pushError = source["pushError"];
	    }
	}
	export class AiConfigSave {
	    llmBaseUrl: string;
	    llmModel: string;
	    llmApiKey: string;
	    embeddingBaseUrl: string;
	    embeddingModel: string;
	    embeddingApiKey: string;
	    embeddingDim?: number;
	    rerankBaseUrl: string;
	    rerankModel: string;
	    rerankApiKey: string;
	    asrEnabled?: boolean;
	    asrSpeakerEnabled?: boolean;

	    static createFrom(source: any = {}) {
	        return new AiConfigSave(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.llmBaseUrl = source["llmBaseUrl"];
	        this.llmModel = source["llmModel"];
	        this.llmApiKey = source["llmApiKey"];
	        this.embeddingBaseUrl = source["embeddingBaseUrl"];
	        this.embeddingModel = source["embeddingModel"];
	        this.embeddingApiKey = source["embeddingApiKey"];
	        this.embeddingDim = source["embeddingDim"];
	        this.rerankBaseUrl = source["rerankBaseUrl"];
	        this.rerankModel = source["rerankModel"];
	        this.rerankApiKey = source["rerankApiKey"];
	        this.asrEnabled = source["asrEnabled"];
	        this.asrSpeakerEnabled = source["asrSpeakerEnabled"];
	    }
	}
	export class Capacity {
	    enabled: boolean;
	    usableBytes: number;
	    poolBytes: number;
	    reservedBytes: number;
	    committedBytes: number;
	    usedBytes: number;
	    unlimitedCount: number;

	    static createFrom(source: any = {}) {
	        return new Capacity(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.enabled = source["enabled"];
	        this.usableBytes = source["usableBytes"];
	        this.poolBytes = source["poolBytes"];
	        this.reservedBytes = source["reservedBytes"];
	        this.committedBytes = source["committedBytes"];
	        this.usedBytes = source["usedBytes"];
	        this.unlimitedCount = source["unlimitedCount"];
	    }
	}
	export class CollaborationCreate {
	    spaceType: string;
	    spaceName: string;
	    description: string;
	    deptId?: string;
	    ownerId?: string;
	    quotaBytes: number;

	    static createFrom(source: any = {}) {
	        return new CollaborationCreate(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.spaceType = source["spaceType"];
	        this.spaceName = source["spaceName"];
	        this.description = source["description"];
	        this.deptId = source["deptId"];
	        this.ownerId = source["ownerId"];
	        this.quotaBytes = source["quotaBytes"];
	    }
	}
	export class CollaborationMember {
	    memberType: string;
	    memberId: string;
	    permission: string;
	    name: string;
	    source: string;

	    static createFrom(source: any = {}) {
	        return new CollaborationMember(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.memberType = source["memberType"];
	        this.memberId = source["memberId"];
	        this.permission = source["permission"];
	        this.name = source["name"];
	        this.source = source["source"];
	    }
	}
	export class CollaborationUpdate {
	    spaceName: string;
	    description: string;
	    quotaBytes?: number;
	    status?: string;

	    static createFrom(source: any = {}) {
	        return new CollaborationUpdate(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.spaceName = source["spaceName"];
	        this.description = source["description"];
	        this.quotaBytes = source["quotaBytes"];
	        this.status = source["status"];
	    }
	}
	export class FeatureFlags {
	    userId?: string;
	    knowledge: boolean;
	    meeting: boolean;
	    drive: boolean;
	    shared: boolean;
	    plugin: boolean;

	    static createFrom(source: any = {}) {
	        return new FeatureFlags(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.userId = source["userId"];
	        this.knowledge = source["knowledge"];
	        this.meeting = source["meeting"];
	        this.drive = source["drive"];
	        this.shared = source["shared"];
	        this.plugin = source["plugin"];
	    }
	}
	export class ManagedUser {
	    userId: string;
	    userName: string;
	    nickName: string;
	    deptId: string;
	    deptName: string;
	    status: string;
	    createTime: string;
	    loginDate: string;

	    static createFrom(source: any = {}) {
	        return new ManagedUser(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.userId = source["userId"];
	        this.userName = source["userName"];
	        this.nickName = source["nickName"];
	        this.deptId = source["deptId"];
	        this.deptName = source["deptName"];
	        this.status = source["status"];
	        this.createTime = source["createTime"];
	        this.loginDate = source["loginDate"];
	    }
	}
	export class NewUser {
	    userName: string;
	    nickName: string;
	    password: string;
	    deptId?: string;
	    roleIds?: string[];

	    static createFrom(source: any = {}) {
	        return new NewUser(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.userName = source["userName"];
	        this.nickName = source["nickName"];
	        this.password = source["password"];
	        this.deptId = source["deptId"];
	        this.roleIds = source["roleIds"];
	    }
	}
	export class PermissionAuditExport {
	    csv: string;
	    nextBeforeId?: string;
	    hasMore: boolean;

	    static createFrom(source: any = {}) {
	        return new PermissionAuditExport(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.csv = source["csv"];
	        this.nextBeforeId = source["nextBeforeId"];
	        this.hasMore = source["hasMore"];
	    }
	}
	export class PermissionAuditFlags {
	    knowledge?: boolean;
	    meeting?: boolean;
	    drive?: boolean;
	    shared?: boolean;
	    plugin?: boolean;

	    static createFrom(source: any = {}) {
	        return new PermissionAuditFlags(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.knowledge = source["knowledge"];
	        this.meeting = source["meeting"];
	        this.drive = source["drive"];
	        this.shared = source["shared"];
	        this.plugin = source["plugin"];
	    }
	}
	export class PermissionAuditItem {
	    auditId: string;
	    actorId?: string;
	    action: string;
	    targetId?: string;
	    targetUserId?: string;
	    createTime: string;
	    beforePermissions?: PermissionAuditFlags;
	    afterPermissions?: PermissionAuditFlags;

	    static createFrom(source: any = {}) {
	        return new PermissionAuditItem(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.auditId = source["auditId"];
	        this.actorId = source["actorId"];
	        this.action = source["action"];
	        this.targetId = source["targetId"];
	        this.targetUserId = source["targetUserId"];
	        this.createTime = source["createTime"];
	        this.beforePermissions = this.convertValues(source["beforePermissions"], PermissionAuditFlags);
	        this.afterPermissions = this.convertValues(source["afterPermissions"], PermissionAuditFlags);
	    }

		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class PermissionAuditPage {
	    items: PermissionAuditItem[];
	    nextBeforeId?: string;
	    hasMore: boolean;

	    static createFrom(source: any = {}) {
	        return new PermissionAuditPage(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.items = this.convertValues(source["items"], PermissionAuditItem);
	        this.nextBeforeId = source["nextBeforeId"];
	        this.hasMore = source["hasMore"];
	    }

		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class PermissionAuditQuery {
	    limit: number;
	    beforeId?: string;
	    targetUserId?: string;
	    actorId?: string;
	    action?: string;
	    fromTime?: string;
	    toTime?: string;

	    static createFrom(source: any = {}) {
	        return new PermissionAuditQuery(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.limit = source["limit"];
	        this.beforeId = source["beforeId"];
	        this.targetUserId = source["targetUserId"];
	        this.actorId = source["actorId"];
	        this.action = source["action"];
	        this.fromTime = source["fromTime"];
	        this.toTime = source["toTime"];
	    }
	}
	export class PermissionBaseline {
	    revision: number;
	    knowledge: boolean;
	    meeting: boolean;
	    drive: boolean;
	    shared: boolean;
	    plugin: boolean;

	    static createFrom(source: any = {}) {
	        return new PermissionBaseline(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.revision = source["revision"];
	        this.knowledge = source["knowledge"];
	        this.meeting = source["meeting"];
	        this.drive = source["drive"];
	        this.shared = source["shared"];
	        this.plugin = source["plugin"];
	    }
	}
	export class PermissionHandoverAssets {
	    personalActiveFiles: number;
	    personalRecycledFiles: number;
	    personalRegisteredBytes: number;
	    sharedUploadedFiles: number;
	    explicitSpaceGrants: number;
	    explicitFileGrants: number;

	    static createFrom(source: any = {}) {
	        return new PermissionHandoverAssets(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.personalActiveFiles = source["personalActiveFiles"];
	        this.personalRecycledFiles = source["personalRecycledFiles"];
	        this.personalRegisteredBytes = source["personalRegisteredBytes"];
	        this.sharedUploadedFiles = source["sharedUploadedFiles"];
	        this.explicitSpaceGrants = source["explicitSpaceGrants"];
	        this.explicitFileGrants = source["explicitFileGrants"];
	    }
	}
	export class PermissionResolution {
	    permissions: FeatureFlags;
	    permissionSource: string;
	    baselineRevision?: number;

	    static createFrom(source: any = {}) {
	        return new PermissionResolution(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.permissions = this.convertValues(source["permissions"], FeatureFlags);
	        this.permissionSource = source["permissionSource"];
	        this.baselineRevision = source["baselineRevision"];
	    }

		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class PermissionHandoverSummary {
	    userId: string;
	    status: string;
	    deptId?: string;
	    permission: PermissionResolution;
	    adminScope: string;
	    assignedRoleCount: number;
	    assets: PermissionHandoverAssets;
	    assetCoverage: string;
	    transferSupported: boolean;

	    static createFrom(source: any = {}) {
	        return new PermissionHandoverSummary(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.userId = source["userId"];
	        this.status = source["status"];
	        this.deptId = source["deptId"];
	        this.permission = this.convertValues(source["permission"], PermissionResolution);
	        this.adminScope = source["adminScope"];
	        this.assignedRoleCount = source["assignedRoleCount"];
	        this.assets = this.convertValues(source["assets"], PermissionHandoverAssets);
	        this.assetCoverage = source["assetCoverage"];
	        this.transferSupported = source["transferSupported"];
	    }

		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}

	export class SharedMember {
	    memberType: string;
	    memberId: string;
	    permission: string;
	    name: string;

	    static createFrom(source: any = {}) {
	        return new SharedMember(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.memberType = source["memberType"];
	        this.memberId = source["memberId"];
	        this.permission = source["permission"];
	        this.name = source["name"];
	    }
	}
	export class Space {
	    spaceId: string;
	    spaceType: string;
	    ownerId: string;
	    spaceName: string;
	    deptId: string;
	    description: string;
	    quotaBytes: number;
	    usedBytes: number;
	    status: string;
	    permission: string;

	    static createFrom(source: any = {}) {
	        return new Space(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.spaceId = source["spaceId"];
	        this.spaceType = source["spaceType"];
	        this.ownerId = source["ownerId"];
	        this.spaceName = source["spaceName"];
	        this.deptId = source["deptId"];
	        this.description = source["description"];
	        this.quotaBytes = source["quotaBytes"];
	        this.usedBytes = source["usedBytes"];
	        this.status = source["status"];
	        this.permission = source["permission"];
	    }
	}
	export class UserPage {
	    total: number;
	    rows: ManagedUser[];

	    static createFrom(source: any = {}) {
	        return new UserPage(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.total = source["total"];
	        this.rows = this.convertValues(source["rows"], ManagedUser);
	    }

		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class UserQuery {
	    pageNum: number;
	    pageSize: number;
	    keyword: string;
	    status: string;

	    static createFrom(source: any = {}) {
	        return new UserQuery(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.pageNum = source["pageNum"];
	        this.pageSize = source["pageSize"];
	        this.keyword = source["keyword"];
	        this.status = source["status"];
	    }
	}

}

export namespace api {

	export class Status {
	    core: boolean;
	    discovery: boolean;
	    receiver: boolean;
	    webdav: boolean;
	    cloudEnabled: boolean;

	    static createFrom(source: any = {}) {
	        return new Status(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.core = source["core"];
	        this.discovery = source["discovery"];
	        this.receiver = source["receiver"];
	        this.webdav = source["webdav"];
	        this.cloudEnabled = source["cloudEnabled"];
	    }
	}

}

export namespace cloud {

	export class File {
	    key: string;
	    name: string;
	    size: number;
	    contentType: string;
	    // Go type: time
	    lastModified: any;
	    previewKind: string;
	    fileId: number;
	    // Go type: time
	    createdAt?: any;
	    uploadByName?: string;
	    versionId?: number;

	    static createFrom(source: any = {}) {
	        return new File(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.key = source["key"];
	        this.name = source["name"];
	        this.size = source["size"];
	        this.contentType = source["contentType"];
	        this.lastModified = this.convertValues(source["lastModified"], null);
	        this.previewKind = source["previewKind"];
	        this.fileId = source["fileId"];
	        this.createdAt = this.convertValues(source["createdAt"], null);
	        this.uploadByName = source["uploadByName"];
	        this.versionId = source["versionId"];
	    }

		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class Preview {
	    key: string;
	    name: string;
	    kind: string;
	    contentType: string;
	    size: number;
	    contentUrl?: string;
	    text?: string;
	    truncated?: boolean;

	    static createFrom(source: any = {}) {
	        return new Preview(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.key = source["key"];
	        this.name = source["name"];
	        this.kind = source["kind"];
	        this.contentType = source["contentType"];
	        this.size = source["size"];
	        this.contentUrl = source["contentUrl"];
	        this.text = source["text"];
	        this.truncated = source["truncated"];
	    }
	}

}

export namespace delivery {

	export class Member {
	    userId: string;
	    userName: string;
	    nickName: string;
	    deptName: string;
	    avatar: string;

	    static createFrom(source: any = {}) {
	        return new Member(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.userId = source["userId"];
	        this.userName = source["userName"];
	        this.nickName = source["nickName"];
	        this.deptName = source["deptName"];
	        this.avatar = source["avatar"];
	    }
	}
	export class Source {
	    fileId: string;
	    sourceVersion: number;
	    contentMd5: string;

	    static createFrom(source: any = {}) {
	        return new Source(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.fileId = source["fileId"];
	        this.sourceVersion = source["sourceVersion"];
	        this.contentMd5 = source["contentMd5"];
	    }
	}
	export class Outgoing {
	    requestId: string;
	    batchId: string;
	    recipientId: string;
	    recipientName: string;
	    fileName: string;
	    localPath: string;
	    objectPath: string;
	    size: number;
	    // Go type: time
	    modifiedAt: any;
	    source?: Source;
	    state: string;
	    error: string;
	    // Go type: time
	    createdAt: any;
	    // Go type: time
	    retryAt: any;
	    attempts: number;

	    static createFrom(source: any = {}) {
	        return new Outgoing(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.requestId = source["requestId"];
	        this.batchId = source["batchId"];
	        this.recipientId = source["recipientId"];
	        this.recipientName = source["recipientName"];
	        this.fileName = source["fileName"];
	        this.localPath = source["localPath"];
	        this.objectPath = source["objectPath"];
	        this.size = source["size"];
	        this.modifiedAt = this.convertValues(source["modifiedAt"], null);
	        this.source = this.convertValues(source["source"], Source);
	        this.state = source["state"];
	        this.error = source["error"];
	        this.createdAt = this.convertValues(source["createdAt"], null);
	        this.retryAt = this.convertValues(source["retryAt"], null);
	        this.attempts = source["attempts"];
	    }

		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class Record {
	    deliveryId: string;
	    batchId: string;
	    senderId: string;
	    recipientId: string;
	    senderName: string;
	    recipientName: string;
	    fileName: string;
	    fileSize: number;
	    contentMd5: string;
	    state: string;
	    createdAt: string;
	    notifiedAt: string;
	    completedAt: string;
	    receiveMode: string;
	    canDownload: boolean;
	    localPath: string;
	    localState: string;
	    localError: string;

	    static createFrom(source: any = {}) {
	        return new Record(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.deliveryId = source["deliveryId"];
	        this.batchId = source["batchId"];
	        this.senderId = source["senderId"];
	        this.recipientId = source["recipientId"];
	        this.senderName = source["senderName"];
	        this.recipientName = source["recipientName"];
	        this.fileName = source["fileName"];
	        this.fileSize = source["fileSize"];
	        this.contentMd5 = source["contentMd5"];
	        this.state = source["state"];
	        this.createdAt = source["createdAt"];
	        this.notifiedAt = source["notifiedAt"];
	        this.completedAt = source["completedAt"];
	        this.receiveMode = source["receiveMode"];
	        this.canDownload = source["canDownload"];
	        this.localPath = source["localPath"];
	        this.localState = source["localState"];
	        this.localError = source["localError"];
	    }
	}
	export class Page {
	    items: Record[];
	    nextCursor: string;
	    outgoing: Outgoing[];
	    offlineMessage?: string;

	    static createFrom(source: any = {}) {
	        return new Page(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.items = this.convertValues(source["items"], Record);
	        this.nextCursor = source["nextCursor"];
	        this.outgoing = this.convertValues(source["outgoing"], Outgoing);
	        this.offlineMessage = source["offlineMessage"];
	    }

		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class Preference {
	    senderId: string;
	    senderName: string;
	    mode: string;

	    static createFrom(source: any = {}) {
	        return new Preference(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.senderId = source["senderId"];
	        this.senderName = source["senderName"];
	        this.mode = source["mode"];
	    }
	}

	export class Settings {
	    saveDir: string;
	    receiveMode: string;
	    sound: boolean;
	    notifications: boolean;
	    quickSend: boolean;
	    shortcut: string;

	    static createFrom(source: any = {}) {
	        return new Settings(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.saveDir = source["saveDir"];
	        this.receiveMode = source["receiveMode"];
	        this.sound = source["sound"];
	        this.notifications = source["notifications"];
	        this.quickSend = source["quickSend"];
	        this.shortcut = source["shortcut"];
	    }
	}

}

export namespace desktop {

	export class McpConnection {
	    url: string;
	    token: string;

	    static createFrom(source: any = {}) {
	        return new McpConnection(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.url = source["url"];
	        this.token = source["token"];
	    }
	}
	export class Snapshot {
	    status: api.Status;
	    peers: discovery.Peer[];
	    tasks: task.Task[];

	    static createFrom(source: any = {}) {
	        return new Snapshot(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.status = this.convertValues(source["status"], api.Status);
	        this.peers = this.convertValues(source["peers"], discovery.Peer);
	        this.tasks = this.convertValues(source["tasks"], task.Task);
	    }

		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}

}

export namespace desktopapp {

	export class AdminDept {
	    deptId: string;
	    deptName: string;

	    static createFrom(source: any = {}) {
	        return new AdminDept(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.deptId = source["deptId"];
	        this.deptName = source["deptName"];
	    }
	}
	export class AdminSharedMember {
	    memberType: string;
	    memberId: string;
	    permission: string;
	    name: string;

	    static createFrom(source: any = {}) {
	        return new AdminSharedMember(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.memberType = source["memberType"];
	        this.memberId = source["memberId"];
	        this.permission = source["permission"];
	        this.name = source["name"];
	    }
	}
	export class AuthUser {
	    loggedIn: boolean;
	    userId: string;
	    userName: string;
	    nickName: string;
	    avatar: string;
	    isAdmin: boolean;
	    adminScope: string;
	    features: account.FeatureFlags;

	    static createFrom(source: any = {}) {
	        return new AuthUser(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.loggedIn = source["loggedIn"];
	        this.userId = source["userId"];
	        this.userName = source["userName"];
	        this.nickName = source["nickName"];
	        this.avatar = source["avatar"];
	        this.isAdmin = source["isAdmin"];
	        this.adminScope = source["adminScope"];
	        this.features = this.convertValues(source["features"], account.FeatureFlags);
	    }

		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class CloudSelectedMutation {
	    space: string;
	    key: string;
	    fileId: string;
	    versionId: string;
	    expectedUserId: string;
	    targetDir: string;
	    operationId: string;
	    recursive?: boolean;

	    static createFrom(source: any = {}) {
	        return new CloudSelectedMutation(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.space = source["space"];
	        this.key = source["key"];
	        this.fileId = source["fileId"];
	        this.versionId = source["versionId"];
	        this.expectedUserId = source["expectedUserId"];
	        this.targetDir = source["targetDir"];
	        this.operationId = source["operationId"];
	        this.recursive = source["recursive"];
	    }
	}
	export class CloudTransferFailure {
	    key: string;
	    error: string;

	    static createFrom(source: any = {}) {
	        return new CloudTransferFailure(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.key = source["key"];
	        this.error = source["error"];
	    }
	}
	export class CloudTransferBatch {
	    batchId: string;
	    queuedFiles: number;
	    directoryCount: number;
	    targetPath: string;
	    failures: CloudTransferFailure[];

	    static createFrom(source: any = {}) {
	        return new CloudTransferBatch(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.batchId = source["batchId"];
	        this.queuedFiles = source["queuedFiles"];
	        this.directoryCount = source["directoryCount"];
	        this.targetPath = source["targetPath"];
	        this.failures = this.convertValues(source["failures"], CloudTransferFailure);
	    }

		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}

	export class DriveFileVo {
	    key: string;
	    name: string;
	    size: number;
	    // Go type: time
	    lastModified: any;
	    fileId: string;
	    versionId: string;
	    uploadByName: string;
	    effectiveRole?: string;
	    contentType: string;
	    previewKind: string;
	    // Go type: time
	    createdAt?: any;

	    static createFrom(source: any = {}) {
	        return new DriveFileVo(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.key = source["key"];
	        this.name = source["name"];
	        this.size = source["size"];
	        this.lastModified = this.convertValues(source["lastModified"], null);
	        this.fileId = source["fileId"];
	        this.versionId = source["versionId"];
	        this.uploadByName = source["uploadByName"];
	        this.effectiveRole = source["effectiveRole"];
	        this.contentType = source["contentType"];
	        this.previewKind = source["previewKind"];
	        this.createdAt = this.convertValues(source["createdAt"], null);
	    }

		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class DriveDirectoryPageVo {
	    items: DriveFileVo[];
	    nextCursor: string;
	    hasMore: boolean;
	    indexing: boolean;
	    legacy: boolean;
	    starredPaths: string[];

	    static createFrom(source: any = {}) {
	        return new DriveDirectoryPageVo(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.items = this.convertValues(source["items"], DriveFileVo);
	        this.nextCursor = source["nextCursor"];
	        this.hasMore = source["hasMore"];
	        this.indexing = source["indexing"];
	        this.legacy = source["legacy"];
	        this.starredPaths = source["starredPaths"];
	    }

		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}

	export class FilesDroppedEvent {
	    files: string[];
	    dirs: string[];

	    static createFrom(source: any = {}) {
	        return new FilesDroppedEvent(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.files = source["files"];
	        this.dirs = source["dirs"];
	    }
	}
	export class NativeWorkspaceInfo {
	    space: string;
	    spaceName: string;
	    state: string;
	    canOpen: boolean;
	    canCache: boolean;
	    readOnly: boolean;
	    message: string;
	    localContentRetained: boolean;

	    static createFrom(source: any = {}) {
	        return new NativeWorkspaceInfo(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.space = source["space"];
	        this.spaceName = source["spaceName"];
	        this.state = source["state"];
	        this.canOpen = source["canOpen"];
	        this.canCache = source["canCache"];
	        this.readOnly = source["readOnly"];
	        this.message = source["message"];
	        this.localContentRetained = source["localContentRetained"];
	    }
	}
	export class PluginInvokeResult {
	    ok: boolean;
	    data?: number[];
	    error?: string;

	    static createFrom(source: any = {}) {
	        return new PluginInvokeResult(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.ok = source["ok"];
	        this.data = source["data"];
	        this.error = source["error"];
	    }
	}
	export class ServiceEndpoints {
	    knowledgeUrl: string;
	    knowledgeUrlSource: string;
	    knowledgeUrlAuthoritative: boolean;
	    platformBaseUrl: string;

	    static createFrom(source: any = {}) {
	        return new ServiceEndpoints(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.knowledgeUrl = source["knowledgeUrl"];
	        this.knowledgeUrlSource = source["knowledgeUrlSource"];
	        this.knowledgeUrlAuthoritative = source["knowledgeUrlAuthoritative"];
	        this.platformBaseUrl = source["platformBaseUrl"];
	    }
	}
	export class Settings {
	    deviceName: string;
	    receiveDir: string;
	    webdavRoot: string;

	    static createFrom(source: any = {}) {
	        return new Settings(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.deviceName = source["deviceName"];
	        this.receiveDir = source["receiveDir"];
	        this.webdavRoot = source["webdavRoot"];
	    }
	}
	export class SharedFileVo {
	    key: string;
	    name: string;
	    size: number;
	    uploadByName: string;
	    fileId: string;

	    static createFrom(source: any = {}) {
	        return new SharedFileVo(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.key = source["key"];
	        this.name = source["name"];
	        this.size = source["size"];
	        this.uploadByName = source["uploadByName"];
	        this.fileId = source["fileId"];
	    }
	}
	export class UpdateAssetInfo {
	    id: string;
	    kind: string;
	    filename: string;
	    size: number;
	    sha256: string;

	    static createFrom(source: any = {}) {
	        return new UpdateAssetInfo(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.kind = source["kind"];
	        this.filename = source["filename"];
	        this.size = source["size"];
	        this.sha256 = source["sha256"];
	    }
	}
	export class UpdateCheckResult {
	    currentVersion: string;
	    latestVersion: string;
	    hasUpdate: boolean;
	    notes: string;
	    publishedAt: string;
	    asset?: UpdateAssetInfo;
	    installedMode: boolean;
	    canAutoInstall: boolean;

	    static createFrom(source: any = {}) {
	        return new UpdateCheckResult(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.currentVersion = source["currentVersion"];
	        this.latestVersion = source["latestVersion"];
	        this.hasUpdate = source["hasUpdate"];
	        this.notes = source["notes"];
	        this.publishedAt = source["publishedAt"];
	        this.asset = this.convertValues(source["asset"], UpdateAssetInfo);
	        this.installedMode = source["installedMode"];
	        this.canAutoInstall = source["canAutoInstall"];
	    }

		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}

}

export namespace discovery {

	export class Peer {
	    deviceId: string;
	    deviceName: string;
	    ip: string;
	    transferPort: number;
	    // Go type: time
	    lastSeen: any;

	    static createFrom(source: any = {}) {
	        return new Peer(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.deviceId = source["deviceId"];
	        this.deviceName = source["deviceName"];
	        this.ip = source["ip"];
	        this.transferPort = source["transferPort"];
	        this.lastSeen = this.convertValues(source["lastSeen"], null);
	    }

		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}

}

export namespace drive {

	export class DirectoryQuery {
	    directory: string;
	    query: string;
	    sort: string;
	    direction: string;
	    filter: string;
	    kind: string;
	    cursor: string;
	    limit: number;

	    static createFrom(source: any = {}) {
	        return new DirectoryQuery(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.directory = source["directory"];
	        this.query = source["query"];
	        this.sort = source["sort"];
	        this.direction = source["direction"];
	        this.filter = source["filter"];
	        this.kind = source["kind"];
	        this.cursor = source["cursor"];
	        this.limit = source["limit"];
	    }
	}
	export class FileMemberCandidate {
	    memberType: string;
	    memberId: string;
	    memberName: string;
	    grantable: boolean;

	    static createFrom(source: any = {}) {
	        return new FileMemberCandidate(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.memberType = source["memberType"];
	        this.memberId = source["memberId"];
	        this.memberName = source["memberName"];
	        this.grantable = source["grantable"];
	    }
	}
	export class FileMemberRole {
	    memberType: string;
	    memberId: string;
	    role: string;
	    memberName?: string;
	    grantable?: boolean;

	    static createFrom(source: any = {}) {
	        return new FileMemberRole(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.memberType = source["memberType"];
	        this.memberId = source["memberId"];
	        this.role = source["role"];
	        this.memberName = source["memberName"];
	        this.grantable = source["grantable"];
	    }
	}
	export class RecycleEntryView {
	    directory: boolean;
	    batchId: string;
	    snapshotState: string;
	    fileId: string;
	    path: string;
	    originPath: string;
	    size: number;
	    versionId: number;
	    // Go type: time
	    deletedAt?: any;

	    static createFrom(source: any = {}) {
	        return new RecycleEntryView(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.directory = source["directory"];
	        this.batchId = source["batchId"];
	        this.snapshotState = source["snapshotState"];
	        this.fileId = source["fileId"];
	        this.path = source["path"];
	        this.originPath = source["originPath"];
	        this.size = source["size"];
	        this.versionId = source["versionId"];
	        this.deletedAt = this.convertValues(source["deletedAt"], null);
	    }

		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class ShareLink {
	    shareId: string;
	    token: string;
	    url: string;
	    fileName: string;
	    fileSize: number;
	    // Go type: time
	    expiresAt?: any;
	    revoked: boolean;
	    visitCount: number;
	    // Go type: time
	    createdAt?: any;

	    static createFrom(source: any = {}) {
	        return new ShareLink(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.shareId = source["shareId"];
	        this.token = source["token"];
	        this.url = source["url"];
	        this.fileName = source["fileName"];
	        this.fileSize = source["fileSize"];
	        this.expiresAt = this.convertValues(source["expiresAt"], null);
	        this.revoked = source["revoked"];
	        this.visitCount = source["visitCount"];
	        this.createdAt = this.convertValues(source["createdAt"], null);
	    }

		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class VersionEntry {
	    versionId: number;
	    fileSize: number;
	    contentMd5?: string;
	    // Go type: time
	    createdAt?: any;
	    createdBy?: string;

	    static createFrom(source: any = {}) {
	        return new VersionEntry(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.versionId = source["versionId"];
	        this.fileSize = source["fileSize"];
	        this.contentMd5 = source["contentMd5"];
	        this.createdAt = this.convertValues(source["createdAt"], null);
	        this.createdBy = source["createdBy"];
	    }

		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}

}

export namespace fsutil {

	export class DriveInfo {
	    letter: string;
	    label: string;
	    type: string;
	    totalBytes: number;
	    freeBytes: number;
	    usedPct: number;

	    static createFrom(source: any = {}) {
	        return new DriveInfo(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.letter = source["letter"];
	        this.label = source["label"];
	        this.type = source["type"];
	        this.totalBytes = source["totalBytes"];
	        this.freeBytes = source["freeBytes"];
	        this.usedPct = source["usedPct"];
	    }
	}
	export class FileEntry {
	    name: string;
	    path: string;
	    isDir: boolean;
	    size: number;
	    // Go type: time
	    modTime: any;
	    ext: string;

	    static createFrom(source: any = {}) {
	        return new FileEntry(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.path = source["path"];
	        this.isDir = source["isDir"];
	        this.size = source["size"];
	        this.modTime = this.convertValues(source["modTime"], null);
	        this.ext = source["ext"];
	    }

		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}

}

export namespace knowledge {

	export class Context {
	    doc_id?: string;
	    file_id?: string;
	    version_id?: string;
	    filename?: string;
	    score?: number;
	    ingested_at?: string;
	    text: string;
	    block_ids: string[];

	    static createFrom(source: any = {}) {
	        return new Context(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.doc_id = source["doc_id"];
	        this.file_id = source["file_id"];
	        this.version_id = source["version_id"];
	        this.filename = source["filename"];
	        this.score = source["score"];
	        this.ingested_at = source["ingested_at"];
	        this.text = source["text"];
	        this.block_ids = source["block_ids"];
	    }
	}
	export class SourceRef {
	    doc_id?: string;
	    score?: number;
	    ingested_at?: string;

	    static createFrom(source: any = {}) {
	        return new SourceRef(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.doc_id = source["doc_id"];
	        this.score = source["score"];
	        this.ingested_at = source["ingested_at"];
	    }
	}
	export class Answer {
	    answer: string;
	    sources: SourceRef[];
	    contexts: Context[];

	    static createFrom(source: any = {}) {
	        return new Answer(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.answer = source["answer"];
	        this.sources = this.convertValues(source["sources"], SourceRef);
	        this.contexts = this.convertValues(source["contexts"], Context);
	    }

		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class ArchiveResult {
	    doc_id: string;
	    filename: string;
	    chunks: number;
	    chars: number;

	    static createFrom(source: any = {}) {
	        return new ArchiveResult(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.doc_id = source["doc_id"];
	        this.filename = source["filename"];
	        this.chunks = source["chunks"];
	        this.chars = source["chars"];
	    }
	}
	export class CitedDoc {
	    file_id: string;
	    count: number;

	    static createFrom(source: any = {}) {
	        return new CitedDoc(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.file_id = source["file_id"];
	        this.count = source["count"];
	    }
	}

	export class DocumentSourceLocation {
	    page?: number;
	    sheet?: string;
	    slide?: number;
	    paragraph?: number;
	    table?: number;
	    row?: number;

	    static createFrom(source: any = {}) {
	        return new DocumentSourceLocation(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.page = source["page"];
	        this.sheet = source["sheet"];
	        this.slide = source["slide"];
	        this.paragraph = source["paragraph"];
	        this.table = source["table"];
	        this.row = source["row"];
	    }
	}
	export class DocumentBlock {
	    id: string;
	    type: string;
	    text?: string;
	    level?: number;
	    rows?: string[][];
	    source: DocumentSourceLocation;
	    metadata?: Record<string, any>;

	    static createFrom(source: any = {}) {
	        return new DocumentBlock(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.type = source["type"];
	        this.text = source["text"];
	        this.level = source["level"];
	        this.rows = source["rows"];
	        this.source = this.convertValues(source["source"], DocumentSourceLocation);
	        this.metadata = source["metadata"];
	    }

		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class Document {
	    schema_version: number;
	    file_id: string;
	    version_id: string;
	    object_key: string;
	    filename: string;
	    media_type: string;
	    metadata: Record<string, any>;
	    warnings: string[];
	    blocks: DocumentBlock[];
	    source_sha256: string;
	    pipeline_version: string;

	    static createFrom(source: any = {}) {
	        return new Document(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.schema_version = source["schema_version"];
	        this.file_id = source["file_id"];
	        this.version_id = source["version_id"];
	        this.object_key = source["object_key"];
	        this.filename = source["filename"];
	        this.media_type = source["media_type"];
	        this.metadata = source["metadata"];
	        this.warnings = source["warnings"];
	        this.blocks = this.convertValues(source["blocks"], DocumentBlock);
	        this.source_sha256 = source["source_sha256"];
	        this.pipeline_version = source["pipeline_version"];
	    }

		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}

	export class DocumentSummary {
	    can_retry: boolean;
	    retry_count: number;
	    can_download: boolean;
	    job_id: string;
	    file_id: string;
	    version_id: string;
	    filename: string;
	    status: string;
	    stage: string;
	    progress: number;
	    error_code?: string;
	    error_message?: string;
	    owner?: string;
	    updated_at: string;
	    ready: boolean;
	    read_version_id?: string;
	    chunks: number;
	    characters: number;
	    processed_at?: string;
	    source_bytes: number;

	    static createFrom(source: any = {}) {
	        return new DocumentSummary(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.can_retry = source["can_retry"];
	        this.retry_count = source["retry_count"];
	        this.can_download = source["can_download"];
	        this.job_id = source["job_id"];
	        this.file_id = source["file_id"];
	        this.version_id = source["version_id"];
	        this.filename = source["filename"];
	        this.status = source["status"];
	        this.stage = source["stage"];
	        this.progress = source["progress"];
	        this.error_code = source["error_code"];
	        this.error_message = source["error_message"];
	        this.owner = source["owner"];
	        this.updated_at = source["updated_at"];
	        this.ready = source["ready"];
	        this.read_version_id = source["read_version_id"];
	        this.chunks = source["chunks"];
	        this.characters = source["characters"];
	        this.processed_at = source["processed_at"];
	        this.source_bytes = source["source_bytes"];
	    }
	}
	export class DocumentList {
	    documents: DocumentSummary[];

	    static createFrom(source: any = {}) {
	        return new DocumentList(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.documents = this.convertValues(source["documents"], DocumentSummary);
	    }

		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class DocumentManifest {
	    can_download: boolean;
	    file_id: string;
	    version_id: string;
	    filename: string;
	    object_key: string;
	    media_type: string;
	    owner?: string;
	    visible_depts: string;
	    source_bytes: number;
	    blocks: number;
	    characters: number;
	    chunks: number;
	    warnings: string[];
	    processed_at: string;

	    static createFrom(source: any = {}) {
	        return new DocumentManifest(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.can_download = source["can_download"];
	        this.file_id = source["file_id"];
	        this.version_id = source["version_id"];
	        this.filename = source["filename"];
	        this.object_key = source["object_key"];
	        this.media_type = source["media_type"];
	        this.owner = source["owner"];
	        this.visible_depts = source["visible_depts"];
	        this.source_bytes = source["source_bytes"];
	        this.blocks = source["blocks"];
	        this.characters = source["characters"];
	        this.chunks = source["chunks"];
	        this.warnings = source["warnings"];
	        this.processed_at = source["processed_at"];
	    }
	}


	export class DocumentView {
	    manifest: DocumentManifest;
	    document: Document;

	    static createFrom(source: any = {}) {
	        return new DocumentView(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.manifest = this.convertValues(source["manifest"], DocumentManifest);
	        this.document = this.convertValues(source["document"], Document);
	    }

		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class GenerationQuality {
	    total: number;
	    avg_faithfulness?: number;
	    avg_unsupported_ratio?: number;

	    static createFrom(source: any = {}) {
	        return new GenerationQuality(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.total = source["total"];
	        this.avg_faithfulness = source["avg_faithfulness"];
	        this.avg_unsupported_ratio = source["avg_unsupported_ratio"];
	    }
	}
	export class Health {
	    records?: number;
	    documents?: number;
	    llm: string;
	    watch_dirs: number;

	    static createFrom(source: any = {}) {
	        return new Health(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.records = source["records"];
	        this.documents = source["documents"];
	        this.llm = source["llm"];
	        this.watch_dirs = source["watch_dirs"];
	    }
	}
	export class HotwordsResult {
	    words: string[];
	    max: number;

	    static createFrom(source: any = {}) {
	        return new HotwordsResult(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.words = source["words"];
	        this.max = source["max"];
	    }
	}
	export class KnowledgeStats {
	    days: number;
	    total_queries: number;
	    recent_queries: number;
	    blind_spot_count: number;
	    generation: GenerationQuality;
	    most_cited_docs: CitedDoc[];
	    documents: number;
	    llm: string;

	    static createFrom(source: any = {}) {
	        return new KnowledgeStats(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.days = source["days"];
	        this.total_queries = source["total_queries"];
	        this.recent_queries = source["recent_queries"];
	        this.blind_spot_count = source["blind_spot_count"];
	        this.generation = this.convertValues(source["generation"], GenerationQuality);
	        this.most_cited_docs = this.convertValues(source["most_cited_docs"], CitedDoc);
	        this.documents = source["documents"];
	        this.llm = source["llm"];
	    }

		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class MeetingTodo {
	    id: string;
	    task: string;
	    owner_hint: string;
	    due_hint: string;
	    done: boolean;
	    source: string;

	    static createFrom(source: any = {}) {
	        return new MeetingTodo(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.task = source["task"];
	        this.owner_hint = source["owner_hint"];
	        this.due_hint = source["due_hint"];
	        this.done = source["done"];
	        this.source = source["source"];
	    }
	}
	export class MeetingChapter {
	    title: string;
	    start: number;
	    end: number;
	    gist?: string;

	    static createFrom(source: any = {}) {
	        return new MeetingChapter(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.title = source["title"];
	        this.start = source["start"];
	        this.end = source["end"];
	        this.gist = source["gist"];
	    }
	}
	export class MeetingSection {
	    title: string;
	    text: string;
	    bullets: string[];

	    static createFrom(source: any = {}) {
	        return new MeetingSection(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.title = source["title"];
	        this.text = source["text"];
	        this.bullets = source["bullets"];
	    }
	}
	export class MeetingSummary {
	    minutes?: string;
	    key_points?: string[];
	    sections?: MeetingSection[];
	    chapters?: MeetingChapter[];

	    static createFrom(source: any = {}) {
	        return new MeetingSummary(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.minutes = source["minutes"];
	        this.key_points = source["key_points"];
	        this.sections = this.convertValues(source["sections"], MeetingSection);
	        this.chapters = this.convertValues(source["chapters"], MeetingChapter);
	    }

		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class MeetingSegment {
	    start: number;
	    end: number;
	    text: string;
	    speaker: string;

	    static createFrom(source: any = {}) {
	        return new MeetingSegment(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.start = source["start"];
	        this.end = source["end"];
	        this.text = source["text"];
	        this.speaker = source["speaker"];
	    }
	}
	export class Meeting {
	    id: string;
	    title: string;
	    created_at: string;
	    owner?: string;
	    status: string;
	    error?: string;
	    duration_seconds?: number;
	    speaker_count: number;
	    speaker_names: Record<string, string>;
	    segments: MeetingSegment[];
	    edited_segments: number[];
	    summary?: MeetingSummary;
	    keywords: string[];
	    todos: MeetingTodo[];
	    blocks: Record<string, string>;
	    block_errors: Record<string, string>;
	    mindmap?: string;
	    template_id?: string;
	    segment_count: number;

	    static createFrom(source: any = {}) {
	        return new Meeting(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.title = source["title"];
	        this.created_at = source["created_at"];
	        this.owner = source["owner"];
	        this.status = source["status"];
	        this.error = source["error"];
	        this.duration_seconds = source["duration_seconds"];
	        this.speaker_count = source["speaker_count"];
	        this.speaker_names = source["speaker_names"];
	        this.segments = this.convertValues(source["segments"], MeetingSegment);
	        this.edited_segments = source["edited_segments"];
	        this.summary = this.convertValues(source["summary"], MeetingSummary);
	        this.keywords = source["keywords"];
	        this.todos = this.convertValues(source["todos"], MeetingTodo);
	        this.blocks = source["blocks"];
	        this.block_errors = source["block_errors"];
	        this.mindmap = source["mindmap"];
	        this.template_id = source["template_id"];
	        this.segment_count = source["segment_count"];
	    }

		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class MeetingAskResult {
	    answer: string;

	    static createFrom(source: any = {}) {
	        return new MeetingAskResult(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.answer = source["answer"];
	    }
	}

	export class MeetingChatTurn {
	    role: string;
	    content: string;

	    static createFrom(source: any = {}) {
	        return new MeetingChatTurn(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.role = source["role"];
	        this.content = source["content"];
	    }
	}
	export class MeetingLiveCheck {
	    verdict: string;
	    note: string;
	    points: string[];
	    last_line_at: number;
	    checked_at: string;

	    static createFrom(source: any = {}) {
	        return new MeetingLiveCheck(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.verdict = source["verdict"];
	        this.note = source["note"];
	        this.points = source["points"];
	        this.last_line_at = source["last_line_at"];
	        this.checked_at = source["checked_at"];
	    }
	}
	export class MeetingLiveLine {
	    text: string;
	    at: number;

	    static createFrom(source: any = {}) {
	        return new MeetingLiveLine(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.text = source["text"];
	        this.at = source["at"];
	    }
	}
	export class MeetingLiveSession {
	    recording: boolean;
	    lines: MeetingLiveLine[];
	    current: string;
	    elapsed_seconds: number;

	    static createFrom(source: any = {}) {
	        return new MeetingLiveSession(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.recording = source["recording"];
	        this.lines = this.convertValues(source["lines"], MeetingLiveLine);
	        this.current = source["current"];
	        this.elapsed_seconds = source["elapsed_seconds"];
	    }

		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class MeetingLiveView {
	    lines: MeetingLiveLine[];
	    current: string;
	    elapsed_seconds: number;
	    last_line_at: number;
	    active_seconds: boolean;

	    static createFrom(source: any = {}) {
	        return new MeetingLiveView(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.lines = this.convertValues(source["lines"], MeetingLiveLine);
	        this.current = source["current"];
	        this.elapsed_seconds = source["elapsed_seconds"];
	        this.last_line_at = source["last_line_at"];
	        this.active_seconds = source["active_seconds"];
	    }

		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}




	export class MeetingVoiceprint {
	    name: string;
	    sample_seconds: number;
	    updated_at: string;

	    static createFrom(source: any = {}) {
	        return new MeetingVoiceprint(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.sample_seconds = source["sample_seconds"];
	        this.updated_at = source["updated_at"];
	    }
	}
	export class ProcessingJob {
	    retry_count: number;
	    error_code?: string;
	    error_message?: string;
	    id: string;
	    file_id: string;
	    version_id: string;
	    filename: string;
	    status: string;
	    stage: string;
	    progress: number;

	    static createFrom(source: any = {}) {
	        return new ProcessingJob(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.retry_count = source["retry_count"];
	        this.error_code = source["error_code"];
	        this.error_message = source["error_message"];
	        this.id = source["id"];
	        this.file_id = source["file_id"];
	        this.version_id = source["version_id"];
	        this.filename = source["filename"];
	        this.status = source["status"];
	        this.stage = source["stage"];
	        this.progress = source["progress"];
	    }
	}

	export class StatusView {
	    configured: boolean;
	    loggedIn: boolean;
	    serverUrl: string;
	    username: string;
	    role: string;
	    mode: string;

	    static createFrom(source: any = {}) {
	        return new StatusView(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.configured = source["configured"];
	        this.loggedIn = source["loggedIn"];
	        this.serverUrl = source["serverUrl"];
	        this.username = source["username"];
	        this.role = source["role"];
	        this.mode = source["mode"];
	    }
	}

}

export namespace plugin {

	export class Info {
	    id: string;
	    name: string;
	    version: string;
	    description: string;
	    icon: string;
	    entry: string;
	    builtin: boolean;
	    disabled: boolean;
	    permissions: string[];

	    static createFrom(source: any = {}) {
	        return new Info(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.version = source["version"];
	        this.description = source["description"];
	        this.icon = source["icon"];
	        this.entry = source["entry"];
	        this.builtin = source["builtin"];
	        this.disabled = source["disabled"];
	        this.permissions = source["permissions"];
	    }
	}
	export class MarketAsset {
	    id: string;
	    filename: string;
	    sizeBytes: number;
	    sha256: string;

	    static createFrom(source: any = {}) {
	        return new MarketAsset(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.filename = source["filename"];
	        this.sizeBytes = source["sizeBytes"];
	        this.sha256 = source["sha256"];
	    }
	}
	export class MarketItem {
	    id: string;
	    name: string;
	    description: string;
	    icon: string;
	    author: string;
	    version: string;
	    notes: string;
	    publishedAt: string;
	    asset?: MarketAsset;
	    updateAvailable?: boolean;

	    static createFrom(source: any = {}) {
	        return new MarketItem(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.description = source["description"];
	        this.icon = source["icon"];
	        this.author = source["author"];
	        this.version = source["version"];
	        this.notes = source["notes"];
	        this.publishedAt = source["publishedAt"];
	        this.asset = this.convertValues(source["asset"], MarketAsset);
	        this.updateAvailable = source["updateAvailable"];
	    }

		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class PreviewResult {
	    id: string;
	    name: string;
	    version: string;
	    installedVersion: string;
	    isUpdate: boolean;
	    newPermissions: string[];

	    static createFrom(source: any = {}) {
	        return new PreviewResult(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.version = source["version"];
	        this.installedVersion = source["installedVersion"];
	        this.isUpdate = source["isUpdate"];
	        this.newPermissions = source["newPermissions"];
	    }
	}

}

export namespace task {

	export class ProcessIdentity {
	    pid: number;
	    started: string;

	    static createFrom(source: any = {}) {
	        return new ProcessIdentity(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.pid = source["pid"];
	        this.started = source["started"];
	    }
	}
	export class Execution {
	    token: string;
	    process: ProcessIdentity;

	    static createFrom(source: any = {}) {
	        return new Execution(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.token = source["token"];
	        this.process = this.convertValues(source["process"], ProcessIdentity);
	    }

		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class FileFingerprint {
	    exists: boolean;
	    size: number;
	    modifiedNs: number;
	    sha256?: string;
	    md5?: string;

	    static createFrom(source: any = {}) {
	        return new FileFingerprint(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.exists = source["exists"];
	        this.size = source["size"];
	        this.modifiedNs = source["modifiedNs"];
	        this.sha256 = source["sha256"];
	        this.md5 = source["md5"];
	    }
	}

	export class RemoteFingerprint {
	    fileId: number;
	    version: number;
	    size: number;
	    md5?: string;
	    modified?: string;

	    static createFrom(source: any = {}) {
	        return new RemoteFingerprint(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.fileId = source["fileId"];
	        this.version = source["version"];
	        this.size = source["size"];
	        this.md5 = source["md5"];
	        this.modified = source["modified"];
	    }
	}
	export class ResumeIntent {
	    schema: number;
	    space: string;
	    objectKey: string;
	    sourcePath?: string;
	    source: FileFingerprint;
	    expectedVersion: number;
	    remote: RemoteFingerprint;
	    targetPath?: string;
	    targetParent?: string;
	    target: FileFingerprint;

	    static createFrom(source: any = {}) {
	        return new ResumeIntent(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.schema = source["schema"];
	        this.space = source["space"];
	        this.objectKey = source["objectKey"];
	        this.sourcePath = source["sourcePath"];
	        this.source = this.convertValues(source["source"], FileFingerprint);
	        this.expectedVersion = source["expectedVersion"];
	        this.remote = this.convertValues(source["remote"], RemoteFingerprint);
	        this.targetPath = source["targetPath"];
	        this.targetParent = source["targetParent"];
	        this.target = this.convertValues(source["target"], FileFingerprint);
	    }

		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class Task {
	    resumeIntent?: ResumeIntent;
	    execution?: Execution;
	    attempt?: number;
	    retryable: boolean;
	    retryMode?: string;
	    retryReason?: string;
	    controlRequested?: string;
	    controllable?: boolean;
	    hidden?: boolean;
	    ownerId?: string;
	    id: string;
	    kind: string;
	    fileName: string;
	    localPath?: string;
	    direction: string;
	    peer: string;
	    batchId?: string;
	    totalBytes: number;
	    transferredBytes: number;
	    speed: number;
	    status: string;
	    error?: string;
	    errorCode?: string;
	    systemCode?: string;
	    // Go type: time
	    createdAt: any;
	    // Go type: time
	    updatedAt: any;

	    static createFrom(source: any = {}) {
	        return new Task(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.resumeIntent = this.convertValues(source["resumeIntent"], ResumeIntent);
	        this.execution = this.convertValues(source["execution"], Execution);
	        this.attempt = source["attempt"];
	        this.retryable = source["retryable"];
	        this.retryMode = source["retryMode"];
	        this.retryReason = source["retryReason"];
	        this.controlRequested = source["controlRequested"];
	        this.controllable = source["controllable"];
	        this.hidden = source["hidden"];
	        this.ownerId = source["ownerId"];
	        this.id = source["id"];
	        this.kind = source["kind"];
	        this.fileName = source["fileName"];
	        this.localPath = source["localPath"];
	        this.direction = source["direction"];
	        this.peer = source["peer"];
	        this.batchId = source["batchId"];
	        this.totalBytes = source["totalBytes"];
	        this.transferredBytes = source["transferredBytes"];
	        this.speed = source["speed"];
	        this.status = source["status"];
	        this.error = source["error"];
	        this.errorCode = source["errorCode"];
	        this.systemCode = source["systemCode"];
	        this.createdAt = this.convertValues(source["createdAt"], null);
	        this.updatedAt = this.convertValues(source["updatedAt"], null);
	    }

		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}

}

