export namespace main {
	
	export class DisplayState {
	    title: string;
	    tagline: string;
	    actors: string;
	    studio: string;
	    rating: string;
	    progress: number;
	    timeText: string;
	    poster: string;
	    rotation: string;
	    hasItem: boolean;
	
	    static createFrom(source: any = {}) {
	        return new DisplayState(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.title = source["title"];
	        this.tagline = source["tagline"];
	        this.actors = source["actors"];
	        this.studio = source["studio"];
	        this.rating = source["rating"];
	        this.progress = source["progress"];
	        this.timeText = source["timeText"];
	        this.poster = source["poster"];
	        this.rotation = source["rotation"];
	        this.hasItem = source["hasItem"];
	    }
	}

}

