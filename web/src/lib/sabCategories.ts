export function sabCategoryChoices(categories: string[]): string[] {
  return [...new Set(categories.filter((category) => category !== '' && category !== '*'))]
}
