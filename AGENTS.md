# Coding guidelines

- Program to interfaces: separate contracts from implementations and depend on abstractions at component boundaries. Avoid abstractions without a clear responsibility or need.
- Use clear, specific names for functions, variables, types, and interfaces. Names should express intent and domain without relying on comments to be understood.
- Keep functions small and cohesive, each with a single responsibility. Separate independent steps when doing so improves understanding and testing, without unnecessarily fragmenting the code.
- Prefer self-explanatory code over comments. Write comments only when necessary to explain a decision, constraint, or context that is not evident from the code; do not repeat what the code does.
