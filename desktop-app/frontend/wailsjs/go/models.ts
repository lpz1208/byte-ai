export namespace main {
	
	export class TokenUsage {
	    prompt_tokens: number;
	    completion_tokens: number;
	    total_tokens: number;
	
	    static createFrom(source: any = {}) {
	        return new TokenUsage(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.prompt_tokens = source["prompt_tokens"];
	        this.completion_tokens = source["completion_tokens"];
	        this.total_tokens = source["total_tokens"];
	    }
	}
	export class StageOutput {
	    stage?: string;
	    result: string;
	    data?: Record<string, any>;
	    confidence: number;
	    token_usage?: TokenUsage;
	    created_at?: string;
	    files_modified?: string[];
	    test_results?: Record<string, any>;
	
	    static createFrom(source: any = {}) {
	        return new StageOutput(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.stage = source["stage"];
	        this.result = source["result"];
	        this.data = source["data"];
	        this.confidence = source["confidence"];
	        this.token_usage = this.convertValues(source["token_usage"], TokenUsage);
	        this.created_at = source["created_at"];
	        this.files_modified = source["files_modified"];
	        this.test_results = source["test_results"];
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
	export class Pipeline {
	    id: string;
	    status: string;
	    current_stage: string;
	    input: string;
	    human_inputs?: Record<string, string>;
	    stage_outputs: Record<string, StageOutput>;
	    workspace_id?: string;
	    created_at: string;
	    updated_at: string;
	    active_stages?: string[];
	    completed_at?: string;
	    error?: string;
	
	    static createFrom(source: any = {}) {
	        return new Pipeline(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.status = source["status"];
	        this.current_stage = source["current_stage"];
	        this.input = source["input"];
	        this.human_inputs = source["human_inputs"];
	        this.stage_outputs = this.convertValues(source["stage_outputs"], StageOutput, true);
	        this.workspace_id = source["workspace_id"];
	        this.created_at = source["created_at"];
	        this.updated_at = source["updated_at"];
	        this.active_stages = source["active_stages"];
	        this.completed_at = source["completed_at"];
	        this.error = source["error"];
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
	
	
	export class Workspace {
	    id: string;
	    name: string;
	    path: string;
	    created_at: string;
	
	    static createFrom(source: any = {}) {
	        return new Workspace(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.path = source["path"];
	        this.created_at = source["created_at"];
	    }
	}
	export class WorkspaceFile {
	    path: string;
	    name: string;
	    size: number;
	    is_dir: boolean;
	
	    static createFrom(source: any = {}) {
	        return new WorkspaceFile(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.path = source["path"];
	        this.name = source["name"];
	        this.size = source["size"];
	        this.is_dir = source["is_dir"];
	    }
	}
	export class WorkspaceFileContent {
	    path: string;
	    name: string;
	    content: string;
	    size: number;
	
	    static createFrom(source: any = {}) {
	        return new WorkspaceFileContent(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.path = source["path"];
	        this.name = source["name"];
	        this.content = source["content"];
	        this.size = source["size"];
	    }
	}

}

