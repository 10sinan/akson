export type ContainerStatus = 'running' | 'stopped' | 'degraded' | 'restarting';

export interface ContainerPort {
  hostPort: number;
  containerPort: number;
  protocol: 'tcp' | 'udp';
}

export interface ContainerEnvVar {
  key: string;
  value: string;
  secret?: boolean;
}

export interface ContainerItem {
  id: string;
  name: string;
  image: string;
  tag: string;
  status: ContainerStatus;
  statusText: string;
  subtitle: string;
  category: 'core' | 'service' | 'database' | 'worker';
  uptime: string;
  cpuPercent: number;
  memoryUsageMb: number;
  memoryLimitMb: number;
  ports: ContainerPort[];
  traefikRoute?: string;
  network: string;
  ipAddress: string;
  restartCount: number;
  logs: string[];
  env: ContainerEnvVar[];
  /** Set when the container was built from a git repository (akson.git.* labels). */
  git?: ContainerGitSource;
  /** true when Akson created the container (akson.managed=true); only these get a terminal. */
  managed?: boolean;
}

export interface ContainerGitSource {
  url: string;
  branch: string;
  commit: string;
}
