// ezx bootstrap examples/bootstrap/demo.ts
// TypeScript entrypoint: esbuild strips the types, sobek runs the JS.
declare function require(name: string): any;

const { env, log } = require("ezx");

interface Greeting {
	name: string;
	times: number;
}

const greeting: Greeting = {
	name: String(env.get("EZX_GREETING", "world")),
	times: Number(env.get("EZX_TIMES", "1")),
};

for (let i = 0; i < greeting.times; i++) {
	log.info("hello %s", greeting.name);
}
