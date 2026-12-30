// ezx bootstrap examples/bootstrap/demo.ts
// TypeScript entrypoint: esbuild strips types & converts ESM imports, sobek runs the JS.
import { env, log } from "ezx";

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
