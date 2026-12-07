/** The API answered with an error status. */
export class ApiError extends Error {
  readonly status: number;
  /** The stable snake_case code of the problem, such as pool_not_found. */
  readonly code?: string;
  /** The problem type URI of the answer, when it carried one. */
  readonly type?: string;
  /** The seconds the Retry-After header asked to wait, when it carried a number. */
  readonly retryAfter?: number;

  constructor(
    status: number,
    message: string,
    details: { code?: string; type?: string; retryAfter?: number } = {},
  ) {
    super(message);
    this.name = "ApiError";
    this.status = status;
    this.code = details.code;
    this.type = details.type;
    this.retryAfter = details.retryAfter;
  }
}
