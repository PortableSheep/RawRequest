export namespace app {
	
	export class ExamplesForFirstRunResponse {
	    content: string;
	    filePath: string;
	    isFirstRun: boolean;
	
	    static createFrom(source: any = {}) {
	        return new ExamplesForFirstRunResponse(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.content = source["content"];
	        this.filePath = source["filePath"];
	        this.isFirstRun = source["isFirstRun"];
	    }
	}
	export class MockServerStatus {
	    running: boolean;
	    port: number;
	    dbPath: string;
	
	    static createFrom(source: any = {}) {
	        return new MockServerStatus(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.running = source["running"];
	        this.port = source["port"];
	        this.dbPath = source["dbPath"];
	    }
	}
	export class ReleaseInfo {
	    version: string;
	    name: string;
	    publishedAt: string;
	    releaseUrl: string;
	    isCurrent: boolean;
	
	    static createFrom(source: any = {}) {
	        return new ReleaseInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.version = source["version"];
	        this.name = source["name"];
	        this.publishedAt = source["publishedAt"];
	        this.releaseUrl = source["releaseUrl"];
	        this.isCurrent = source["isCurrent"];
	    }
	}
	export class ServiceConnection {
	    baseUrl: string;
	    token: string;
	
	    static createFrom(source: any = {}) {
	        return new ServiceConnection(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.baseUrl = source["baseUrl"];
	        this.token = source["token"];
	    }
	}
	export class UpdateInfo {
	    available: boolean;
	    currentVersion: string;
	    latestVersion: string;
	    releaseUrl: string;
	    releaseNotes: string;
	    releaseName: string;
	    publishedAt: string;
	
	    static createFrom(source: any = {}) {
	        return new UpdateInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.available = source["available"];
	        this.currentVersion = source["currentVersion"];
	        this.latestVersion = source["latestVersion"];
	        this.releaseUrl = source["releaseUrl"];
	        this.releaseNotes = source["releaseNotes"];
	        this.releaseName = source["releaseName"];
	        this.publishedAt = source["publishedAt"];
	    }
	}
	export class VaultInfo {
	    directory: string;
	    keyPath: string;
	    dataPath: string;
	    secretCount: number;
	    envCount: number;
	    keySource: string;
	    hasMasterPassword: boolean;
	    orphanedFiles: string[];
	
	    static createFrom(source: any = {}) {
	        return new VaultInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.directory = source["directory"];
	        this.keyPath = source["keyPath"];
	        this.dataPath = source["dataPath"];
	        this.secretCount = source["secretCount"];
	        this.envCount = source["envCount"];
	        this.keySource = source["keySource"];
	        this.hasMasterPassword = source["hasMasterPassword"];
	        this.orphanedFiles = source["orphanedFiles"];
	    }
	}
	export class WindowState {
	    x: number;
	    y: number;
	    width: number;
	    height: number;
	    maximized: boolean;
	
	    static createFrom(source: any = {}) {
	        return new WindowState(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.x = source["x"];
	        this.y = source["y"];
	        this.width = source["width"];
	        this.height = source["height"];
	        this.maximized = source["maximized"];
	    }
	}
	export class WorkspaceRequest {
	    index: number;
	    name: string;
	    method: string;
	    url: string;
	    group: string;
	
	    static createFrom(source: any = {}) {
	        return new WorkspaceRequest(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.index = source["index"];
	        this.name = source["name"];
	        this.method = source["method"];
	        this.url = source["url"];
	        this.group = source["group"];
	    }
	}
	export class WorkspaceFile {
	    path: string;
	    name: string;
	    requests: WorkspaceRequest[];
	
	    static createFrom(source: any = {}) {
	        return new WorkspaceFile(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.path = source["path"];
	        this.name = source["name"];
	        this.requests = this.convertValues(source["requests"], WorkspaceRequest);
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

export namespace cli {
	
	export class Diagnostic {
	    file?: string;
	    line: number;
	    column: number;
	    endLine: number;
	    endColumn: number;
	    severity: string;
	    code: string;
	    message: string;
	
	    static createFrom(source: any = {}) {
	        return new Diagnostic(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.file = source["file"];
	        this.line = source["line"];
	        this.column = source["column"];
	        this.endLine = source["endLine"];
	        this.endColumn = source["endColumn"];
	        this.severity = source["severity"];
	        this.code = source["code"];
	        this.message = source["message"];
	    }
	}
	export class WorkspaceEnv {
	    environments: Record<string, any>;
	    variables: Record<string, string>;
	    files: string[];
	    problems: string[];
	
	    static createFrom(source: any = {}) {
	        return new WorkspaceEnv(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.environments = source["environments"];
	        this.variables = source["variables"];
	        this.files = source["files"];
	        this.problems = source["problems"];
	    }
	}

}

export namespace importers {
	
	export class ImportedFile {
	    Name: string;
	    Content: string;
	
	    static createFrom(source: any = {}) {
	        return new ImportedFile(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.Name = source["Name"];
	        this.Content = source["Content"];
	    }
	}
	export class ImportResult {
	    Files: ImportedFile[];
	    Warnings: string[];
	
	    static createFrom(source: any = {}) {
	        return new ImportResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.Files = this.convertValues(source["Files"], ImportedFile);
	        this.Warnings = source["Warnings"];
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

export namespace scriptlogstore {
	
	export class Entry {
	    timestamp: string;
	    level: string;
	    source: string;
	    message: string;
	
	    static createFrom(source: any = {}) {
	        return new Entry(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.timestamp = source["timestamp"];
	        this.level = source["level"];
	        this.source = source["source"];
	        this.message = source["message"];
	    }
	}

}

