abstract interface class SecureQueueStorage {
  Future<String?> read(String key);
  Future<void> write(String key, String value);
  Future<void> delete(String key);
  Future<String> sealQueue(String plaintext);
  Future<String> openQueue(String envelope);
  Future<String?> readQueueEnvelope();
  Future<void> writeQueueEnvelope(String envelope);
  Future<void> deleteQueueEnvelope();
}
