export interface User {
  id: string;
  email: string;
  name: string;
  phone: string | null;
  country: string | null;
  address: string | null;
  call_consent_at: string | null;
  created_at: string;
}

export interface AuthResponse {
  token: string;
  expires_at: string;
  user: User;
}
