// A link carries only a task ID. It never changes the configured server.
export function taskLink(taskId: string): string {
  if (!/^[1-9][0-9]{0,18}$/.test(taskId) || BigInt(taskId) > 9223372036854775807n) throw new Error('任务编号无效。');
  return `flowdev://task/${taskId}`;
}

export function taskIdFromLink(value: string): string | null {
  const match = /^flowdev:\/\/task\/([1-9][0-9]{0,18})$/.exec(value);
  if (!match || BigInt(match[1]) > 9223372036854775807n) return null;
  return match[1];
}
