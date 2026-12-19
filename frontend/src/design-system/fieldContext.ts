import { createContext, useContext } from 'react';

export interface FieldContextValue { id: string; describedBy?: string; hasError: boolean }
export const FieldContext = createContext<FieldContextValue | null>(null);
export const useFieldContext = (): FieldContextValue | null => useContext(FieldContext);
