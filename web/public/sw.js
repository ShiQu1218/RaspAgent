self.addEventListener("push", (event) => {
  let data = { title: "RaspAgent", body: "New notification", url: "#/" };
  try {
    if (event.data) data = { ...data, ...event.data.json() };
  } catch {
    // Keep default summary payload if JSON parsing fails.
  }
  event.waitUntil(
    self.registration.showNotification(data.title, {
      body: data.body,
      icon: "/icon.svg",
      data: { url: data.url || "#/" },
    }),
  );
});

self.addEventListener("notificationclick", (event) => {
  event.notification.close();
  const target = (event.notification.data && event.notification.data.url) || "#/";
  event.waitUntil(
    self.clients.matchAll({ type: "window", includeUncontrolled: true }).then((clients) => {
      for (const client of clients) {
        if ("focus" in client) {
          client.navigate(target);
          return client.focus();
        }
      }
      if (self.clients.openWindow) return self.clients.openWindow("/" + target);
    }),
  );
});
