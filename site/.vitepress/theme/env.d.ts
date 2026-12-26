declare module '@localSearchIndex' {
  const indexes: { root: () => Promise<{ default: string }> };
  export default indexes;
}
