// The parts of the generated "wmi" module (appbuild.Client) the runtime uses.
declare module "wmi" {
  export function callHost(message: {
    op: string;
    [key: string]: unknown;
  }): Promise<unknown>;
}
